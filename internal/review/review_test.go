package review

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/reviewer/internal/github"
)

const findingsJSON = `{"scan":"review-abcdef1","commit":"abcdef1234567","base":"0123456789","depth":"standard","phase":"done",
"counts":{"files":1,"funcs":2,"lines":30,"shards":1,"mapped":1,"hunted":1,"points":3,"leads":3,"confirmed":1,"unproven":1,"rejected":1},
"findings":[
{"id":"L1","title":"Offer remains active at expiry","category":"expiry-policy","severity":"high","status":"confirmed","impact":"Displays an expired offer.",
 "claim":"The catalog ends an offer at the expiry minute, but the new comparison still includes that minute.","by":"reader","fix":"Use a strict upper bound.",
 "trace":[{"file":"catalog/offers.go","line":9,"quote":"end := offer.End","note":"The end minute is exclusive."},{"file":"catalog/offers.go","line":10,"quote":"return now <= end","note":"Equality keeps the offer active."}],
 "verdicts":[{"by":"v1","role":"reviewer","confirm":true,"note":"The end is exclusive."},{"by":"v2","role":"reviewer","confirm":true,"note":"Equality is included."}],
 "anchor":{"file":"catalog/offers.go","line":10,"quote":"return now <= end"}},
{"id":"L2","title":"Locale selection","category":"display","severity":"low","status":"unproven","claim":"A locale might be missing."},
{"id":"L3","title":"Duplicate label","category":"display","severity":"low","status":"rejected","claim":"Possible duplicate."}
],
"seams":[{"id":"X1","a":"S1","b":"clock/","edges":["E1"],"checked":"The catalog and clock both count whole minutes","contract":[{"file":"catalog/offers.go","line":10,"quote":"return now <= end"}]},
{"id":"X2","a":"S1","b":"web/","edges":["E2"]}]}`

const mapJSON = `{"nodes":[{"id":"S1","label":"catalog/offers.go","kind":"shard","summary":"The catalog | filters offers by time"},{"id":"P1","kind":"point","label":"p"}]}`

func writeReport(t *testing.T) string {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "findings.json"), []byte(findingsJSON), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "map.json"), []byte(mapJSON), 0o644)
	return dir
}

func TestFormat(t *testing.T) {
	r, err := Load(writeReport(t))
	if err != nil {
		t.Fatal(err)
	}
	in := r.Inline()
	if len(in) != 1 || in[0].ID != "L1" || len(r.Unproven()) != 1 {
		t.Fatalf("inline %d, unproven %d", len(in), len(r.Unproven()))
	}
	c := Comment("o/r", r.Commit, "reviewer", in[0])
	for _, want := range []string{"🟠 High", "Expiry policy", "https://github.com/o/r/blob/abcdef1234567/catalog/offers.go#L10",
		"Confirmed by 2 independent reviewers", "Suggested fix", "Prompt for AI agents", "@reviewer review", "anemos-reviewer:finding " + Fingerprint(in[0])} {
		if !strings.Contains(c, want) {
			t.Errorf("comment lacks %q:\n%s", want, c)
		}
	}
	if Posted([]string{c, "other"})[Fingerprint(in[0])] != true {
		t.Error("a posted finding is not found again")
	}
	w := Walkthrough("o/r", r, "")
	if strings.Contains(w, "Locale selection") || strings.Contains(w, "Duplicate label") {
		t.Fatal("published an uncorroborated claim")
	}
	for _, want := range []string{WalkthroughMarker, "The catalog \\| filters offers by time", "**1 actionable finding**", "Withheld 1 suggestion", "1 lead was rejected", "`review-abcdef1`",
		"1 seam where the change meets other code", "| catalog/offers.go ↔ clock/ | The catalog and clock"} {
		if !strings.Contains(w, want) {
			t.Errorf("walkthrough lacks %q:\n%s", want, w)
		}
	}
	if b := ReviewBody("o/r", r, 1); !strings.Contains(b, "Actionable comments posted: 1") {
		t.Errorf("body: %s", b)
	}
	moved := in[0]
	moved.Anchor = &Cite{File: moved.Anchor.File, Line: 99, Quote: "  " + moved.Anchor.Quote}
	if Fingerprint(moved) != Fingerprint(in[0]) {
		t.Error("a finding that moved down the file is seen as new")
	}
}

func TestFenceOutlastsBackticks(t *testing.T) {
	f := fence("a ``` b", "")
	if !strings.HasPrefix(f, "````\n") {
		t.Fatalf("fence: %q", f)
	}
}

// The review posts the confirmed finding once, inline on its anchor, and not again on the next push.
func TestPostSkipsWhatWasPosted(t *testing.T) {
	var mu sync.Mutex
	var reviews []github.Review
	var posted []string
	var bodyReads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/access_tokens"):
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "t", "expires_at": time.Now().Add(time.Hour)})
		case r.Method == http.MethodGet && r.URL.Path == "/app":
			_ = json.NewEncoder(w).Encode(github.AppInfo{ID: 1, Slug: "argus"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/3/reviews"):
			bodyReads++
			_ = json.NewEncoder(w).Encode([]github.Comment{})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/3/comments"):
			cs := []map[string]any{}
			for _, b := range posted {
				cs = append(cs, map[string]any{"id": 1, "body": b, "user": map[string]string{"type": "Bot", "login": "argus[bot]"}})
			}
			_ = json.NewEncoder(w).Encode(cs)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls/3/reviews"):
			var rv github.Review
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &rv)
			reviews = append(reviews, rv)
			for _, c := range rv.Comments {
				posted = append(posted, c.Body)
			}
			w.WriteHeader(200)
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, 400)
		}
	}))
	defer srv.Close()
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	app, err := github.NewApp(1, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	gh, err := app.ClientFor(context.Background(), 9, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	rep, _ := Load(writeReport(t))
	rn := &Runner{App: app, Cfg: Config{Bot: "reviewer"}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	pr := &github.PullRequest{Number: 3, State: "open"}
	pr.Head.SHA = rep.Commit
	pr.Base.Repo.FullName = "o/r"
	for range 2 {
		if _, err := rn.post(context.Background(), gh, pr, rep); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if bodyReads != 1 {
		t.Errorf("unnecessary review history requests on a duplicate push: %d total", bodyReads)
	}
	if len(reviews) != 1 || len(reviews[0].Comments) != 1 {
		t.Fatalf("reviews: %+v", reviews)
	}
	c := reviews[0].Comments[0]
	if c.Path != "catalog/offers.go" || c.Line != 10 || c.Side != "RIGHT" || reviews[0].Event != "COMMENT" || reviews[0].CommitID != "abcdef1234567" {
		t.Fatalf("comment: %+v", c)
	}
}
