// Package github is the subset of GitHub's REST API used by the reviewer.
// An App signs its own JWTs and exchanges them for narrowly scoped, expiring
// installation tokens. The key and installation credentials stay in memory.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App is shared by the workers of one GitHub App. Configure it before use.
type App struct {
	ID   int64
	Key  *rsa.PrivateKey `json:"-"`
	API  string
	HTTP *http.Client `json:"-"`

	mu      sync.Mutex
	tokens  map[scope]token
	pending map[scope]*exchange
	paused  map[int64]time.Time // shared by an installation, 0 for app JWTs
	now     func() time.Time
}

// Keep cached installation tokens and the private key out of formatted logs.
func (a *App) String() string   { return fmt.Sprintf("GitHub App %d", a.ID) }
func (a *App) GoString() string { return a.String() }

type access uint8

const (
	discover access = iota // metadata only, across one installation
	fetch                  // contents only, for repository maps and git
	publish                // pull requests and their comments
	reaction               // reactions to command comments
	checks                 // opt-in PR checks
	inbox                  // read-only pull request queries
	accessCount
)

type scope struct {
	installation int64
	repo         string // canonical lowercase owner/name, empty only for discovery
	access       access
}

type token struct {
	value   string
	expires time.Time
}

// exchange coalesces concurrent token requests without holding the app's lock
// over HTTP or making a canceled waiter wait for a worker in another project.
type exchange struct {
	done      chan struct{}
	cancel    context.CancelFunc
	tok       token
	err       error
	abandoned bool
}

var errForgotten = errors.New("GitHub repository credential invalidated")

// ForgetRepository removes a project's local grants and cancels its pending
// exchanges. Installation discovery and other projects retain their grants.
// A future registration can request new credentials immediately.
func (a *App) ForgetRepository(installation int64, repo string) {
	if a == nil || installation <= 0 || !ValidRepo(repo) {
		return
	}
	repo = strings.ToLower(repo)
	var cancel []context.CancelFunc
	a.mu.Lock()
	for s := range a.tokens {
		if s.installation == installation && s.repo == repo {
			delete(a.tokens, s)
		}
	}
	for s, x := range a.pending {
		if s.installation == installation && s.repo == repo {
			delete(a.pending, s)
			x.err = errForgotten
			close(x.done)
			cancel = append(cancel, x.cancel)
		}
	}
	a.mu.Unlock()
	for _, stop := range cancel {
		stop()
	}
}

// NewApp reads the app's PEM private key (PKCS#1 as GitHub issues it, or PKCS#8).
func NewApp(id int64, pemKey []byte, api string) (*App, error) {
	if id <= 0 {
		return nil, errors.New("invalid GitHub App ID")
	}
	if api == "" {
		api = "https://api.github.com"
	}
	u, err := url.Parse(api)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(api, "#") {
		return nil, errors.New("invalid GitHub API URL")
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip.IsLoopback()) {
		return nil, errors.New("GitHub API must use HTTPS except on loopback")
	}
	key := parseKey(pemKey)
	if key == nil {
		return nil, errors.New("the GitHub App private key must be one unencrypted PKCS#1 or PKCS#8 RSA PEM key")
	}
	return &App{
		ID: id, Key: key, API: strings.TrimRight(api, "/"),
		HTTP:   &http.Client{Timeout: 30 * time.Second},
		tokens: make(map[scope]token), pending: make(map[scope]*exchange),
		paused: make(map[int64]time.Time), now: time.Now,
	}, nil
}

func parseKey(p []byte) *rsa.PrivateKey {
	p = bytes.TrimSpace(p)
	begin := []byte("-----BEGIN ")
	if !bytes.HasPrefix(p, begin) || bytes.Count(p, begin) != 1 {
		return nil
	}
	block, rest := pem.Decode(p)
	if block == nil || len(rest) != 0 || len(block.Headers) != 0 {
		return nil
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, _ := x509.ParsePKCS1PrivateKey(block.Bytes)
		return key
	case "PRIVATE KEY":
		key, _ := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, _ := key.(*rsa.PrivateKey)
		return rsaKey
	default:
		return nil
	}
}

// JWT is the app's own token, valid for nine minutes from a minute ago, to allow for clock drift.
func (a *App) JWT() (string, error) {
	now := a.now()
	head := b64(`{"alg":"RS256","typ":"JWT"}`)
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": strconv.FormatInt(a.ID, 10)})
	signing := head + "." + b64(string(claims))
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("GitHub App signing failed")
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func b64(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func (a *App) signed(ctx context.Context, method, path string, in, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	jwt, err := a.JWT()
	if err != nil {
		return err
	}
	return a.do(ctx, authorization{value: jwt}, method, path, in, out)
}

func (a *App) issue(ctx context.Context, s scope) (token, error) {
	permissions := map[string]string{"metadata": "read"}
	params := map[string]any{"permissions": permissions}
	if s.repo != "" {
		_, name, _ := strings.Cut(s.repo, "/")
		params["repositories"] = []string{name}
		switch s.access {
		case fetch:
			permissions["contents"] = "read"
		case publish:
			permissions["pull_requests"] = "write"
		case reaction:
			permissions["issues"] = "write"
		case checks:
			permissions["checks"] = "write"
		case inbox:
			permissions["pull_requests"] = "read"
		}
	}
	var out struct {
		Token        string            `json:"token"`
		ExpiresAt    time.Time         `json:"expires_at"`
		Permissions  map[string]string `json:"permissions"`
		Selection    string            `json:"repository_selection"`
		Repositories []Repository      `json:"repositories"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", s.installation)
	if err := a.signed(ctx, http.MethodPost, path, params, &out); err != nil {
		return token{}, fmt.Errorf("installation token: %w", err)
	}
	if out.Token == "" || len(out.Token) > 16384 || !out.ExpiresAt.After(a.now()) ||
		strings.IndexFunc(out.Token, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return token{}, errors.New("GitHub returned an invalid installation token")
	}
	// Some API versions omit optional metadata. Reject explicit grants outside
	// our request, including a different owner with the same repository name.
	if s.repo != "" && (out.Selection != "" && out.Selection != "selected" || out.Repositories != nil &&
		(len(out.Repositories) != 1 || !ValidRepo(out.Repositories[0].FullName) || !strings.EqualFold(out.Repositories[0].FullName, s.repo))) {
		return token{}, errors.New("GitHub returned an unexpected repository scope")
	}
	for key, grant := range out.Permissions {
		if grant != "none" && grant != permissions[key] {
			return token{}, errors.New("GitHub returned unexpected installation permissions")
		}
	}
	return token{value: out.Token, expires: out.ExpiresAt}, nil
}

func (a *App) credential(ctx context.Context, s scope) (string, error) {
	if s.installation <= 0 || s.access >= accessCount || (s.access == discover && s.repo != "") || (s.access != discover && !ValidRepo(s.repo)) {
		return "", errors.New("invalid GitHub installation or repository scope")
	}
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		a.mu.Lock()
		if t, ok := a.tokens[s]; ok && a.now().Add(5*time.Minute).Before(t.expires) {
			a.mu.Unlock()
			return t.value, nil
		}
		if x := a.pending[s]; x != nil {
			a.mu.Unlock()
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-x.done:
				if err := ctx.Err(); err != nil {
					return "", err
				}
				if x.abandoned {
					// The worker that started it stopped. A live waiter can take over.
					continue
				}
				return x.tok.value, x.err
			}
		}
		request, cancel := context.WithCancel(ctx)
		x := &exchange{done: make(chan struct{}), cancel: cancel}
		a.pending[s] = x
		a.mu.Unlock()

		t, err := a.issue(request, s)
		cancel()
		a.mu.Lock()
		// Removal can race with a successful response. Only the original,
		// still-current exchange can populate the cache or release waiters.
		if a.pending[s] != x {
			a.mu.Unlock()
			return "", errForgotten
		}
		delete(a.pending, s)
		x.tok, x.err = t, err
		x.abandoned = err != nil && ctx.Err() != nil
		if x.err == nil {
			// Bound memory even for an installation serving many repositories.
			if len(a.tokens) >= 2048 {
				var oldest scope
				for k, v := range a.tokens {
					if oldest.installation == 0 || v.expires.Before(a.tokens[oldest].expires) {
						oldest = k
					}
				}
				delete(a.tokens, oldest)
			}
			a.tokens[s] = x.tok
		}
		close(x.done)
		a.mu.Unlock()
		return x.tok.value, x.err
	}
}

// ClientFor grants the permissions needed to read and comment on one repository.
func (a *App) ClientFor(ctx context.Context, installation int64, repo string) (*Client, error) {
	return a.client(ctx, scope{installation, repo, publish})
}

// ReadOnlyClientFor is for work that never publishes comments, such as deep maps.
func (a *App) ReadOnlyClientFor(ctx context.Context, installation int64, repo string) (*Client, error) {
	return a.client(ctx, scope{installation, repo, fetch})
}

func (a *App) client(ctx context.Context, s scope) (*Client, error) {
	if s.repo != "" && !ValidRepo(s.repo) {
		return nil, errInput
	}
	s.repo = strings.ToLower(s.repo)
	if _, err := a.credential(ctx, s); err != nil {
		return nil, err
	}
	return &Client{app: a, scope: s}, nil
}
