// Package webhook authenticates GitHub deliveries and routes review requests,
// cancellations, and default-branch updates to separate admission callbacks.
package webhook

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Job identifies a pull request or, when Number is zero, a repository map.
type Job struct {
	// ID is assigned by the service, never by an unsigned delivery header.
	ID           string
	Installation int64
	RepositoryID int64
	Repo         string // owner/name
	Number       int
	// Head is advisory. Workers read the current ref again before running.
	Head      string
	Reason    string
	CommentID int64
	// Approval is created only by the authenticated control plane. An
	// incoming delivery can never attach a manual approval to a job.
	Approval *Approval `json:"-"`
}

// Approval binds a manual review decision to the exact revisions and base
// branch the operator inspected. This is an internal control-plane value.
type Approval struct {
	Head, Base, BaseRef string
	Restricted          bool
	Passes              int // Manual Astra limit. Zero uses the provider default.
	SupplyRun           string
	SupplyChecks        []string
}

// Handler serves the webhook endpoint. Use one instance for all requests and
// configure it before use. Only authenticated, validated jobs reach callbacks.
type Handler struct {
	Secret  []byte
	Bot     string
	Enqueue func(Job)
	Log     *slog.Logger

	// Admit takes precedence over Enqueue. False means the delivery could
	// not be admitted and remains eligible for redelivery.
	Admit func(Job) bool
	// Cancel stops work on a closed PR or one converted to a draft.
	Cancel func(Job)
	// Push requests an incremental map of the current default branch.
	Push func(Job) bool

	// Replay optionally persists accepted deliveries across service restarts.
	Replay *ReplayStore

	replays replayCache
}

const (
	maxBody       = 5 << 20
	maxProcessing = 16
)

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if r.ContentLength > maxBody {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	signatures := r.Header.Values("X-Hub-Signature-256")
	if len(h.Secret) == 0 || len(signatures) != 1 || len(signatures[0]) != len("sha256=")+hex.EncodedLen(sha256.Size) ||
		!strings.HasPrefix(signatures[0], "sha256=") {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	cache := &h.replays
	if h.Replay != nil {
		cache = &h.Replay.cache
	}
	// Bound simultaneous body buffers, including for requests without a
	// Content-Length. The signature must cover the original, unmodified bytes.
	if cache.processing.Add(1) > maxProcessing {
		cache.processing.Add(-1)
		busy(w)
		return
	}
	defer cache.processing.Add(-1)
	var buf bytes.Buffer
	if r.ContentLength > 0 {
		buf.Grow(int(r.ContentLength) + bytes.MinRead)
	}
	if _, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, maxBody)); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "unreadable body", http.StatusBadRequest)
		}
		return
	}
	body := buf.Bytes()
	key, ok := verify(h.Secret, body, signatures[0])
	if !ok {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	events := r.Header.Values("X-GitHub-Event")
	if len(events) != 1 {
		http.Error(w, "expected one event", http.StatusBadRequest)
		return
	}
	if cache.seen(key, time.Now()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	job, action, _ := parse(events[0], body, h.Bot)
	if action == ignore || job.RepositoryID <= 0 ||
		(action == cancel && h.Cancel == nil) || (action == push && h.Push == nil) {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// GitHub signs the body, not the delivery ID or event headers. Deduplicate
	// by the verified digest. Never log or persist payloads, tokens or headers.
	flight, first, err := cache.begin(key, time.Now())
	if err != nil {
		h.storageFailure(w, err)
		return
	}
	if !first {
		if flight != nil {
			select {
			case <-r.Context().Done():
				return
			case <-flight.done:
				if !flight.accepted {
					busy(w)
					return
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	accepted, err := h.dispatch(cache, key, flight, job, action)
	if err != nil {
		h.storageFailure(w, err)
		return
	}
	if h.Log != nil {
		h.Log.Info("webhook", "action", job.Reason, "accepted", accepted)
	}
	if !accepted {
		busy(w)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// Finish before acknowledging. The defer also releases followers and removes
// the empty temporary file if the application callback panics.
func (h *Handler) dispatch(cache *replayCache, key digest, flight *admission, job Job, action route) (accepted bool, err error) {
	defer func() { err = cache.finish(key, flight, accepted, time.Now()) }()
	switch action {
	case cancel:
		h.Cancel(job)
		accepted = true
	case push:
		accepted = h.Push(job)
	case review:
		if h.Admit != nil {
			accepted = h.Admit(job)
		} else if h.Enqueue != nil {
			h.Enqueue(job)
			accepted = true
		}
	}
	return accepted, nil
}

func (h *Handler) storageFailure(w http.ResponseWriter, err error) {
	if h.Log != nil {
		h.Log.Error("webhook receipt", "error", err)
	}
	busy(w)
}

func busy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "30")
	http.Error(w, "temporarily unavailable, redeliver later", http.StatusServiceUnavailable)
}

// Valid authenticates a delivery's X-Hub-Signature-256 in constant time.
// An empty secret accepts nothing.
func Valid(secret, body []byte, header string) bool {
	_, ok := verify(secret, body, header)
	return ok
}

func verify(secret, body []byte, header string) (digest, bool) {
	var signature digest
	sig, ok := strings.CutPrefix(header, "sha256=")
	if len(secret) == 0 || !ok || len(sig) != hex.EncodedLen(sha256.Size) {
		return digest{}, false
	}
	if _, err := hex.Decode(signature[:], []byte(sig)); err != nil {
		return digest{}, false
	}
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	if !hmac.Equal(signature[:], m.Sum(nil)) {
		return digest{}, false
	}
	// A receipt is a digest of the verified authenticator. The file never
	// contains a usable signature or a copy of the signed body.
	return sha256.Sum256(signature[:]), true
}

// These fields come only from the signed body. A missing or null private flag
// has the zero value and never qualifies a repository for review.
type deliveryRepository struct {
	ID            int64   `json:"id"`
	FullName      string  `json:"full_name"`
	DefaultBranch string  `json:"default_branch"`
	Private       bool    `json:"private"`
	Visibility    *string `json:"visibility"`
	Fork          bool    `json:"fork"`
}

func (r deliveryRepository) private() bool {
	return r.Private && (r.Visibility == nil || *r.Visibility == "private")
}

func (r deliveryRepository) matches(target deliveryRepository) bool {
	return r.private() && !r.Fork && r.ID == target.ID && ValidRepo(r.FullName) &&
		strings.EqualFold(r.FullName, target.FullName)
}

type deliveryRef struct {
	SHA  string             `json:"sha"`
	Repo deliveryRepository `json:"repo"`
}

type payload struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Sender struct {
		Type string `json:"type"`
	} `json:"sender"`
	Repository  deliveryRepository `json:"repository"`
	PullRequest *struct {
		Number            int         `json:"number"`
		Draft             bool        `json:"draft"`
		Head              deliveryRef `json:"head"`
		Base              deliveryRef `json:"base"`
		AuthorAssociation string      `json:"author_association"`
		User              struct {
			ID    int64  `json:"id"`
			Type  string `json:"type"`
			Login string `json:"login"`
		} `json:"user"`
	} `json:"pull_request"`
	Issue *struct {
		Number      int       `json:"number"`
		PullRequest *struct{} `json:"pull_request"`
	} `json:"issue"`
	Comment *struct {
		ID                int64  `json:"id"`
		Body              string `json:"body"`
		AuthorAssociation string `json:"author_association"`
		User              struct {
			Type string `json:"type"`
		} `json:"user"`
	} `json:"comment"`
	Ref     string `json:"ref"`
	After   string `json:"after"`
	Deleted bool   `json:"deleted"`
}

type route uint8

const (
	ignore route = iota
	review
	cancel
	push
)

var (
	repositoryRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,38}/[a-zA-Z0-9_.-]{1,100}$`)
	authorRE     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	commitRE     = regexp.MustCompile(`^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)
)

func trustedAssociation(association string) bool {
	return association == "OWNER" || association == "MEMBER" || association == "COLLABORATOR"
}

// ValidRepo checks the owner/name form before use in URLs or file names.
func ValidRepo(name string) bool {
	return repositoryRE.MatchString(name) && !strings.HasSuffix(name, "/.") && !strings.HasSuffix(name, "/..")
}

func validCommit(sha string) bool {
	return commitRE.MatchString(sha) && strings.Trim(sha, "0") != ""
}

func validBranch(branch string) bool {
	if branch == "" || len(branch) > 1024 || branch == "@" || strings.HasPrefix(branch, "-") ||
		strings.HasSuffix(branch, ".") || strings.Contains(branch, "..") || strings.Contains(branch, "@{") ||
		strings.ContainsAny(branch, "~^:?*[\\") || strings.IndexFunc(branch, unicode.IsControl) >= 0 ||
		strings.IndexFunc(branch, unicode.IsSpace) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// Parse turns a review delivery into a job. Cancellation and push events do
// not request reviews and are handled separately by Handler.
func Parse(event string, body []byte, bot string) (Job, bool, string) {
	j, action, why := parse(event, body, bot)
	if action != review {
		return Job{}, false, why
	}
	return j, true, ""
}

func parse(event string, body []byte, bot string) (Job, route, string) {
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return Job{}, ignore, "not JSON"
	}
	if p.Installation.ID <= 0 || p.Repository.ID <= 0 || !ValidRepo(p.Repository.FullName) {
		return Job{}, ignore, "invalid installation or repository"
	}
	j := Job{Installation: p.Installation.ID, RepositoryID: p.Repository.ID, Repo: p.Repository.FullName}
	switch event {
	case "pull_request":
		if p.PullRequest == nil || p.PullRequest.Number <= 0 {
			return Job{}, ignore, "no pull request"
		}
		j.Number, j.Head, j.Reason = p.PullRequest.Number, p.PullRequest.Head.SHA, p.Action
		switch p.Action {
		case "closed", "converted_to_draft":
			return j, cancel, "action " + p.Action
		case "opened", "synchronize", "reopened", "ready_for_review":
		default:
			return Job{}, ignore, "unsupported action"
		}
		// A signed close or draft can still stop existing work after the
		// head repository disappears or the project's visibility changes.
		if p.PullRequest.Draft {
			if p.Action == "synchronize" {
				return j, cancel, "draft"
			}
			return Job{}, ignore, "draft"
		}
		if !validCommit(j.Head) {
			return Job{}, ignore, "invalid commit"
		}
		if !p.Repository.private() {
			return Job{}, ignore, "repository is not explicitly private"
		}
		pr := p.PullRequest
		if p.Repository.Fork || !pr.Head.Repo.matches(p.Repository) || !pr.Base.Repo.matches(p.Repository) {
			return Job{}, ignore, "pull request must stay within the same private repository"
		}
		if p.Sender.Type == "Bot" || pr.User.Type != "User" || pr.User.ID <= 0 || !authorRE.MatchString(pr.User.Login) ||
			strings.EqualFold(pr.User.Login, "ghost") || !trustedAssociation(pr.AuthorAssociation) {
			return Job{}, ignore, "untrusted pull request author"
		}
		return j, review, ""

	case "issue_comment":
		if p.Action != "created" || p.Issue == nil || p.Issue.Number <= 0 ||
			p.Issue.PullRequest == nil || p.Comment == nil || p.Comment.ID <= 0 {
			return Job{}, ignore, "not a new comment on a pull request"
		}
		// An issue_comment identifies the commenter, not the PR author or
		// head repository. The worker must check the live PR before review.
		if !p.Repository.private() {
			return Job{}, ignore, "repository is not explicitly private"
		}
		if p.Comment.User.Type != "User" {
			return Job{}, ignore, "a bot's comment or unknown account"
		}
		if !trustedAssociation(p.Comment.AuthorAssociation) {
			return Job{}, ignore, "author may not command reviews"
		}
		if !Commands(bot, p.Comment.Body) {
			return Job{}, ignore, "no command"
		}
		j.Number, j.Reason, j.CommentID = p.Issue.Number, "command", p.Comment.ID
		return j, review, ""

	case "push":
		if p.Deleted || !validCommit(p.After) || !validBranch(p.Repository.DefaultBranch) ||
			p.Ref != "refs/heads/"+p.Repository.DefaultBranch {
			return Job{}, ignore, "event push is not a default-branch update"
		}
		j.Head, j.Reason = p.After, "push"
		return j, push, "event push"
	}
	return Job{}, ignore, "unsupported event"
}

// Commands checks for an explicit @bot review on a single line. Skip quoted
// replies, indented code, fenced examples and HTML comments so documentation
// pasted by a trusted contributor does not inadvertently start a paid run.
func Commands(bot, body string) bool {
	if bot == "" || len(bot) > 100 || !utf8.ValidString(bot) || strings.ContainsAny(bot, " \t\r\n") {
		return false
	}
	re := regexp.MustCompile(`(?i)^@` + regexp.QuoteMeta(bot) + `(\[bot\])?[ \t]+review([ \t]|$)`)
	var fence string
	hidden := false
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSuffix(line, "\r")
		text := strings.TrimLeft(line, " ")
		if len(line)-len(text) > 3 {
			continue
		}
		if fence != "" {
			if strings.HasPrefix(text, fence) && strings.Trim(strings.TrimSpace(text), fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if hidden {
			hidden = !strings.Contains(text, "-->")
			continue
		}
		if strings.HasPrefix(text, "```") || strings.HasPrefix(text, "~~~") {
			fence = text[:len(text)-len(strings.TrimLeft(text, text[:1]))]
			continue
		}
		if _, rest, opens := strings.Cut(text, "<!--"); opens {
			hidden = !strings.Contains(rest, "-->")
			continue
		}
		if re.MatchString(text) {
			return true
		}
	}
	return false
}
