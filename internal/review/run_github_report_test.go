package review

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/webhook"
)

// Restricted workers use the packaged launcher. Exercise their publication
// boundary with an admitted, synthetic result and an in-process GitHub App.
type restrictedReportFixture struct {
	pollFixture
	runner Runner
	out    Outcome
}

func newRestrictedReportFixture(t *testing.T) restrictedReportFixture {
	t.Helper()
	f := trustedPollFixture()
	f.repo.Private = false
	f.job.Reason = "manual"
	f.job.Approval = &webhook.Approval{Restricted: true, Head: f.job.Head, Base: f.pr.Base.SHA, BaseRef: f.pr.Base.Ref}
	return restrictedReportFixture{
		pollFixture: f,
		runner:      Runner{App: maintenanceApp(t), Cfg: Config{GitHubReports: true, FileOnly: true}, PolicyCurrent: func() bool { return true }},
		out: Outcome{
			Head: f.job.Head, Base: f.pr.Base.SHA, BaseRef: f.pr.Base.Ref, Restricted: true,
			Status: "completed", Message: "Restricted review complete. Findings remain in Argus.",
			Coverage: &ReviewCoverage{Paths: 2, Verified: 2, Started: 2, Planned: 2},
			Findings: []Summary{
				{Severity: "high", Path: "palette.go", Line: 8, Confirms: 3, Title: "Invalid index drops the first color"},
				{Severity: "medium", Path: "palette.go", Line: 9, Confirms: 2, Title: "Sensitive text omitted"},
			},
		},
	}
}

func TestRestrictedReportRefusesBeforeWriteGrant(t *testing.T) {
	for name, mutate := range map[string]func(*restrictedReportFixture){
		"changed visibility": func(f *restrictedReportFixture) { f.runner.Cfg.ReportPrivate = true },
		"opt out":            func(f *restrictedReportFixture) { f.runner.Cfg.GitHubReports = false },
		"checkout worker":    func(f *restrictedReportFixture) { f.runner.Cfg.FileOnly = false },
		"unrestricted":       func(f *restrictedReportFixture) { f.out.Restricted = false },
		"webhook":            func(f *restrictedReportFixture) { f.job.Reason = "opened" },
		"watch":              func(f *restrictedReportFixture) { f.job.Reason = "poll" },
		"no approval":        func(f *restrictedReportFixture) { f.job.Approval = nil },
		"wrong approval":     func(f *restrictedReportFixture) { f.job.Approval.Restricted = false },
		"stale approval":     func(f *restrictedReportFixture) { f.job.Approval.Base = f.job.Head },
		"other repo":         func(f *restrictedReportFixture) { f.repo.ID++ },
		"closed":             func(f *restrictedReportFixture) { f.pr.State = "closed" },
		"head changed":       func(f *restrictedReportFixture) { f.pr.Head.SHA = f.pr.Base.SHA },
		"base changed":       func(f *restrictedReportFixture) { f.out.Base = f.out.Head },
		"retargeted":         func(f *restrictedReportFixture) { f.out.BaseRef = "release" },
		"missing policy":     func(f *restrictedReportFixture) { f.runner.PolicyCurrent = nil },
		"revoked":            func(f *restrictedReportFixture) { f.runner.PolicyCurrent = func() bool { return false } },
		"no coverage":        func(f *restrictedReportFixture) { f.out.Coverage = nil },
		"no verified pass":   func(f *restrictedReportFixture) { f.out.Status = "partial"; f.out.Coverage.Verified = 0 },
		"failed":             func(f *restrictedReportFixture) { f.out.Status = "failed" },
		"running":            func(f *restrictedReportFixture) { f.out.Status = "running" },
		"canceled":           func(f *restrictedReportFixture) {},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRestrictedReportFixture(t)
			mutate(&f)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if name == "canceled" {
				cancel()
			}
			before := f.out.Message
			// maintenanceApp rejects any request, including a token exchange.
			f.runner.publishRestrictedReport(ctx, f.job, &f.pr, &f.repo, &f.out)
			if f.out.GitHubReport != nil || f.out.Message != before {
				t.Fatal("ineligible review attempted publication")
			}
		})
	}
}

func TestRestrictedReportDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, status   string
		grants, writes int
		failed         bool
	}{
		{"complete", "completed", 1, 1, false},
		{"partial", "partial", 1, 1, false},
		{"malformed coverage", "partial", 0, 0, true},
		{"grant denied", "completed", 1, 0, true},
		{"revoked during grant", "completed", 1, 0, false},
		{"write denied", "partial", 1, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestrictedReportFixture(t)
			f.out.Status = tc.status
			if tc.name == "malformed coverage" {
				f.out.Coverage.Verified = 3
			} else if tc.status == "partial" {
				f.out.Coverage.Verified = 1
			}
			if tc.status == "partial" {
				f.out.Message = f.out.Coverage.description()
			}
			check, summary := gateResult("high", f.out)
			grants, writes := 0, 0
			current := true
			f.runner.PolicyCurrent = func() bool { return current }
			const private = "synthetic private API error"
			const comments = "/repos/Synthetic/Palette/issues/7/comments"
			f.runner.App.HTTP.Transport = reviewTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/app/installations/8/access_tokens" && r.Method == "POST" {
					grants++
					var in struct {
						Repositories []string
						Permissions  map[string]string
					}
					if json.NewDecoder(r.Body).Decode(&in) != nil || !slices.Equal(in.Repositories, []string{"palette"}) ||
						!maps.Equal(in.Permissions, map[string]string{"metadata": "read", "pull_requests": "write"}) {
						t.Fatal("incorrect publication scope")
					}
					if tc.name == "grant denied" {
						http.Error(w, private, http.StatusForbidden)
						return
					}
					current = tc.name != "revoked during grant"
					_ = json.NewEncoder(w).Encode(map[string]any{"token": "fixture", "expires_at": time.Now().Add(time.Hour)})
					return
				}
				if !current || r.URL.Path != comments || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Fatal("unexpected request or missing publication grant")
				}
				switch r.Method {
				case "GET":
					_ = json.NewEncoder(w).Encode([]string{})
				case "POST":
					writes++
					var payload struct{ Body string }
					want, _, _, err := GitHubReportBody(f.job.Repo, f.job.Number, f.out, "findings")
					if err != nil || json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Body != want {
						t.Fatal("unexpected report payload")
					}
					if tc.name == "write denied" {
						http.Error(w, private, http.StatusForbidden)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]int{"id": 42})
				default:
					t.Fatal("unexpected publication method")
				}
			})}
			f.runner.publishRestrictedReport(t.Context(), f.job, &f.pr, &f.repo, &f.out)
			after, text := gateResult("high", f.out)
			if grants != tc.grants || writes != tc.writes || f.out.Status != tc.status || f.out.Posted != 0 ||
				check != after || summary != text || strings.Contains(f.out.Message, private) {
				t.Fatalf("grants=%d writes=%d status=%s gate=%s", grants, writes, f.out.Status, after)
			}
			receipt := f.out.GitHubReport
			if !current {
				if receipt != nil {
					t.Fatal("published after policy revocation")
				}
				return
			}
			want := GitHubReport{Mode: "findings", Failed: tc.failed}
			if !tc.failed {
				want.URL = "https://github.com/Synthetic/Palette/pull/7#issuecomment-42"
				want.Shown, want.Withheld = 1, 1
				if strings.Contains(f.out.Message, "Findings stay local") || strings.Contains(f.out.Message, "Findings remain in Argus") {
					t.Error("published findings still labelled local")
				}
			}
			if receipt == nil || *receipt != want {
				t.Fatalf("unexpected report receipt %+v", receipt)
			}
		})
	}
}

func TestRecordGitHubReportReplacesDeliveryMessage(t *testing.T) {
	out := Outcome{Status: "partial", Message: "Incomplete review. Findings stay local.", GateConclusion: "action_required"}
	ok := GitHubReport{Mode: "summary", URL: "https://github.com/o/r/pull/1#issuecomment-2", Withheld: 3}
	out.RecordGitHubReport(ok)
	success := out.Message
	for range 2 {
		out.RecordGitHubReport(GitHubReport{Mode: "findings", Failed: true, URL: "private error", Shown: 9})
	}
	if out.GitHubReport == nil || *out.GitHubReport != (GitHubReport{Mode: "findings", Failed: true}) ||
		strings.Contains(out.Message, "published") || strings.Count(out.Message, "Could not confirm") != 1 {
		t.Fatal("failure receipt retained private details or stale messages")
	}
	for range 2 {
		out.RecordGitHubReport(ok)
	}
	if out.Status != "partial" || out.GateConclusion != "action_required" || out.Message != success ||
		!strings.HasPrefix(success, "Incomplete review.") || strings.Count(success, "published") != 1 || *out.GitHubReport != ok {
		t.Fatal("repeated publication changed the verdict or duplicated the delivery message")
	}
}
