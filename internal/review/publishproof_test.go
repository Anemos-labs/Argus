package review

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
)

// A successful restricted worker requires the packaged, kernel-confined
// launcher. Exercise the real conclusion selector and GitHub wire format
// separately with synthetic outcomes, without changing the launcher.
func TestPublicationProofRestrictedConclusions(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := github.NewApp(17, data, "https://fixture.invalid")
	if err != nil {
		t.Fatal(err)
	}
	var body []byte
	const repo = "synthetic/palettes"
	const sha = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	app.HTTP.Transport = reviewTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /app/installations/9/access_tokens":
			var in struct {
				Permissions  map[string]string
				Repositories []string
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || !maps.Equal(in.Permissions, map[string]string{"metadata": "read", "checks": "write"}) || !slices.Equal(in.Repositories, []string{"palettes"}) {
				t.Error("expected one repository and check-only write access")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "fixture", "expires_at": time.Now().Add(time.Hour)})
		case "POST /repos/" + repo + "/check-runs":
			var start struct {
				Name, Status string
				Head         string `json:"head_sha"`
				Reference    string `json:"external_id"`
				Output       struct{ Title, Summary string }
			}
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			if d.Decode(&start) != nil || !strings.HasPrefix(start.Reference, "argus-") || start.Name != github.CheckName || start.Status != "in_progress" || start.Head != sha ||
				start.Output.Title != "Preparing the review" ||
				start.Output.Summary != "Argus is fetching this revision and checking the commits. Follow the run under Live activity in Argus." {
				t.Error("unexpected data in restricted check start")
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"id": 88})
		case "PATCH /repos/" + repo + "/check-runs/88":
			if body != nil {
				t.Error("duplicate check completion")
			}
			payload, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				t.Error(readErr)
			}
			body = payload
		default:
			t.Error("unexpected GitHub write or request during a restricted check")
		}
	})}
	check, err := app.ChecksClientFor(t.Context(), 9, repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mode, status, severity  string
		rule, build, unresolved, high bool
		want                          string
	}{
		{"cancel takes precedence", "high", "canceled", "critical", true, true, true, true, "cancelled"},
		{"revision superseded", "all", "skipped", "critical", true, true, true, true, "cancelled"},
		{"rule before partial", "all", "partial", "high", true, true, true, true, "failure"},
		{"incomplete", "all", "partial", "", false, true, true, true, "neutral"},
		{"rule before error", "high", "failed", "high", true, true, true, true, "failure"},
		{"worker failed", "high", "failed", "", false, false, false, false, "neutral"},
		{"rule for build change", "all", "completed", "high", true, true, true, true, "failure"},
		{"build finding", "high", "completed", "critical", false, true, true, true, "failure"},
		{"confirmed before unresolved", "high", "completed", "high", false, false, true, true, "failure"},
		{"critical", "high", "completed", "critical", false, false, false, false, "failure"},
		{"explicit lower threshold", "all", "completed", "low", false, false, false, false, "failure"},
		{"unconfirmed high is advisory", "high", "completed", "medium", false, false, true, true, "success"},
		{"unconfirmed any is advisory", "all", "completed", "", false, false, true, false, "success"},
		{"strict high", "high-strict", "completed", "medium", false, false, true, true, "action_required"},
		{"strict any", "all-strict", "completed", "", false, false, true, false, "action_required"},
		{"strict build finding", "all-strict", "completed", "critical", false, true, true, true, "failure"},
		{"clean dependency", "high", "completed", "", false, true, false, false, "success"},
		{"strict unconfirmed dependency", "all-strict", "completed", "", false, true, true, true, "action_required"},
		{"below threshold", "high", "completed", "medium", false, false, true, false, "success"},
		{"clear", "all", "completed", "", false, false, false, false, "success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var first []byte
			for i, private := range []string{"saffron", "turquoise"} {
				out := Outcome{Status: tc.status, Restricted: true, Head: sha, Message: private, BaseRef: private}
				issue := policy.Failure{Name: private, Path: private + ".go", Reason: private}
				if tc.rule {
					out.PolicyFailures = []policy.Failure{issue}
				}
				if tc.build {
					out.SupplyChain = policy.SupplyChainWithGitlinks([]string{private + "/package.json"}, nil)
				}
				if tc.unresolved {
					out.Unresolved = 1
				}
				if tc.high {
					out.UnresolvedHigh = 1
				}
				if tc.severity != "" {
					out.Findings = []Summary{{Severity: tc.severity, Path: issue.Path, Title: private, SupportingModels: []string{private}, Line: 41 + i, Confirms: 3 + i}}
				}
				result, summary := gateDecision(tc.mode, out)
				if result.Conclusion() != tc.want || strings.Contains(summary, private) || strings.Contains(summary, "pull request review") {
					t.Fatal("incorrect conclusion or a disclosure in the private review summary")
				}
				body = nil
				run, err := check.StartCheck(t.Context(), repo, out.Head)
				if err != nil || run.Finish(t.Context(), result, summary) != nil {
					t.Fatal("restricted check did not complete")
				}
				var sent struct {
					Status, Conclusion string
					Output             map[string]string
				}
				decoder := json.NewDecoder(bytes.NewReader(body))
				decoder.DisallowUnknownFields()
				if decoder.Decode(&sent) != nil || sent.Status != "completed" || sent.Conclusion != tc.want ||
					len(sent.Output) != 2 || sent.Output["title"] == "" || sent.Output["summary"] == "" || bytes.Contains(body, []byte(private)) {
					t.Fatal("unexpected private check shape or content")
				}
				if first != nil && !bytes.Equal(first, body) {
					t.Fatal("changing private details changed the public check")
				}
				first = body
			}
		})
	}
}
