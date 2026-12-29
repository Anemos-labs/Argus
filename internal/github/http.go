package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 8 << 20

// A page decoder validates the complete bounded document while streaming
// rows. It may consult pagination relations but never follows remote URLs.
type pageDecoder interface {
	decodePage(data []byte, status int, links []string) error
}

type authorization struct {
	installation int64
	value        string
}

// Error retains a status for callers (e.g. the 422 inline-review fallback).
// Neither the request URL nor GitHub's response body is safe to publish.
type Error struct {
	Status     int
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	return fmt.Sprintf("GitHub API %d %s", e.Status, http.StatusText(e.Status))
}

var (
	errTransport = errors.New("GitHub API connection failed")
	errResponse  = errors.New("invalid GitHub API response")
	errSize      = errors.New("GitHub API response exceeds size limit")
)

// do retries bounded idempotent reads. On an interrupted POST or PATCH we
// cannot tell if GitHub already applied the write, so never replay it here.
func (a *App) do(ctx context.Context, auth authorization, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	var payload []byte
	if in != nil {
		var err error
		payload, err = json.Marshal(in)
		if err != nil {
			return errors.New("invalid GitHub API request")
		}
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := a.request(ctx, auth, method, path, payload, out)
		if err == nil || method != http.MethodGet || attempt >= 2 {
			return err
		}
		delay := retryDelay(err, attempt)
		if delay <= 0 || delay > 5*time.Second {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryDelay(err error, attempt int) time.Duration {
	backoff := (250 * time.Millisecond) << attempt
	if errors.Is(err, errTransport) {
		return backoff
	}
	var api *Error
	if !errors.As(err, &api) {
		return 0
	}
	switch api.Status {
	case 408, 500, 502, 503, 504:
		return max(backoff, api.RetryAfter)
	case 403, 429:
		if api.RetryAfter > 0 {
			return max(backoff, api.RetryAfter)
		}
	}
	return 0
}

func retryAfter(h http.Header, now time.Time) time.Duration {
	var wait time.Duration
	if s := h.Get("Retry-After"); s != "" {
		if secs, err := strconv.ParseUint(s, 10, 32); err == nil {
			wait = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(s); err == nil {
			wait = t.Sub(now)
		} else {
			wait = time.Minute
		}
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			wait = max(wait, time.Unix(reset, 0).Sub(now))
		} else {
			wait = max(wait, time.Minute)
		}
	}
	return max(wait, 0)
}

// A secondary limit may arrive as an ordinary 403 or 422 without a delay
// header. Keep the distinction from a bad inline location, which can be
// retried as a body-only review. Never retain or report the raw API message.
func limitedByGitHub(res *http.Response) bool {
	switch res.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden, http.StatusUnprocessableEntity:
		var body struct {
			Message string `json:"message"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&body) != nil {
			return false
		}
		text := strings.ToLower(body.Message)
		return strings.Contains(text, "rate limit") || strings.Contains(text, "abuse detection") ||
			strings.Contains(text, "spam") || strings.Contains(text, "submitted too quickly")
	}
	return false
}

// GitHub shares an installation's rate budget across repositories. Carry a
// cooldown over to the next worker, without stalling other installations.
func (a *App) pause(installation int64, delay time.Duration) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	until, exists := a.paused[installation]
	if delay > 0 && now.Add(delay).After(until) {
		if !exists && len(a.paused) >= 2048 {
			for id, deadline := range a.paused {
				if !deadline.After(now) {
					delete(a.paused, id)
				}
			}
			if len(a.paused) >= 2048 {
				return delay
			}
		}
		until = now.Add(delay)
		a.paused[installation] = until
	}
	if until.After(now) {
		return until.Sub(now)
	}
	delete(a.paused, installation)
	return 0
}

func (a *App) request(ctx context.Context, auth authorization, method, path string, payload []byte, out any) error {
	if delay := a.pause(auth.installation, 0); delay > 0 {
		return &Error{Status: http.StatusTooManyRequests, RetryAfter: delay}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.API+path, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid GitHub API request")
	}
	req.Header.Set("Authorization", "Bearer "+auth.value)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "anemos-argus")
	if len(payload) != 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	// A moved repository must be rediscovered before it can be reviewed.
	// Never forward a credential, app JWT or review body to a redirect target.
	client := *a.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return connectionError(ctx, err)
	}
	defer res.Body.Close()
	delay := retryAfter(res.Header, a.now())
	if delay == 0 && limitedByGitHub(res) {
		delay = time.Minute
	}
	if delay > 0 {
		a.pause(auth.installation, delay)
	}
	if res.StatusCode/100 != 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return &Error{Status: res.StatusCode, RetryAfter: delay}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil
	}
	if res.ContentLength > maxResponse {
		return errSize
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return connectionError(ctx, err)
	}
	if len(data) > maxResponse {
		return errSize
	}
	if page, ok := out.(pageDecoder); ok {
		return page.decodePage(data, res.StatusCode, res.Header.Values("Link"))
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) || json.Unmarshal(data, out) != nil {
		return errResponse
	}
	return nil
}

func connectionError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errTransport
}
