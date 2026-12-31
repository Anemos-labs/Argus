package review

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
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
		name, status               string
		grants, summaries, reviews int
		failed, threadFailure      bool
	}{
		{"complete", "completed", 1, 1, 1, false, false},
		{"partial", "partial", 1, 1, 1, false, false},
		{"malformed coverage", "partial", 0, 0, 0, true, false},
		{"grant denied", "completed", 1, 0, 0, true, false},
		{"revoked during grant", "completed", 1, 0, 0, false, false},
		{"summary denied", "partial", 1, 1, 1, true, false},
		{"review denied", "completed", 1, 1, 1, false, true},
		{"push during listing", "completed", 1, 0, 0, true, false},
		{"summary only push", "completed", 1, 0, 0, true, false},
		{"visibility changed", "completed", 1, 0, 0, true, false},
		{"push during readback", "completed", 1, 0, 1, true, false},
		{"retarget during readback", "partial", 1, 0, 1, true, false},
		{"closed during readback", "completed", 1, 0, 1, true, false},
		{"policy revoked during recheck", "completed", 1, 0, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRestrictedReportFixture(t)
			f.out.Status = tc.status
			if tc.name == "summary only push" {
				f.out.Findings = f.out.Findings[1:]
			}
			remotePR, remoteRepo := f.pr, f.repo
			if tc.name == "malformed coverage" {
				f.out.Coverage.Verified = 3
			} else if tc.status == "partial" {
				f.out.Coverage.Verified = 1
			}
			if tc.status == "partial" {
				f.out.Message = f.out.Coverage.description()
			}
			check, summary := gateResult("high", f.out)
			grants, summaries, reviews := 0, 0, 0
			plan, planErr := GitHubThreadPlan(f.job.Repo, f.job.Number, f.out)
			inline, conversation := []github.Comment{}, []github.Comment{}
			appUser := github.User{Type: "Bot", Login: "argus[bot]"}
			app := &github.AppInfo{ID: f.runner.App.ID}
			current := true
			f.runner.PolicyCurrent = func() bool { return current }
			const private = "synthetic private API error"
			const comments = "/repos/Synthetic/Palette/issues/7/comments"
			const pull = "/repos/Synthetic/Palette/pulls/7"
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
				if !current || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Fatal("unexpected request or missing publication grant")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /repos/Synthetic/Palette":
					_ = json.NewEncoder(w).Encode(remoteRepo)
				case "GET " + pull:
					if tc.name == "policy revoked during recheck" {
						current = false
					}
					_ = json.NewEncoder(w).Encode(remotePR)
				case "GET " + comments:
					switch tc.name {
					case "push during listing", "summary only push":
						remotePR.Head.SHA = strings.Repeat("c", 40)
					case "visibility changed":
						remoteRepo.Private = !remoteRepo.Private
					}
					_ = json.NewEncoder(w).Encode(conversation)
				case "POST " + comments:
					summaries++
					var payload struct{ Body string }
					if planErr != nil || json.NewDecoder(r.Body).Decode(&payload) != nil ||
						!strings.Contains(payload.Body, "[Reviewed changes](https://github.com/"+f.job.Repo+"/compare/"+f.out.Base+"..."+f.out.Head+")") ||
						strings.Contains(payload.Body, "Sensitive text omitted") || strings.Contains(payload.Body, "#discussion_r73") == tc.threadFailure {
						t.Fatal("unexpected summary payload")
					}
					if tc.name == "summary denied" {
						http.Error(w, private, http.StatusForbidden)
						return
					}
					conversation = append(conversation, github.Comment{ID: 42, Body: payload.Body, User: appUser, Via: app})
					_ = json.NewEncoder(w).Encode(conversation[0])
				case "GET " + pull + "/comments":
					if len(inline) > 0 {
						switch tc.name {
						case "push during readback":
							remotePR.Head.SHA = strings.Repeat("c", 40)
						case "retarget during readback":
							remotePR.Base.Ref = "release"
						case "closed during readback":
							remotePR.State = "closed"
						}
					}
					_ = json.NewEncoder(w).Encode(inline)
				case "POST " + pull + "/reviews":
					reviews++
					var review github.Review
					if summaries != 0 || planErr != nil || len(plan.Threads) != 1 ||
						json.NewDecoder(r.Body).Decode(&review) != nil || review.Event != "COMMENT" ||
						review.CommitID != f.job.Head || review.Body != plan.ReviewBody || len(review.Comments) != 1 {
						t.Fatal("unexpected review payload or missing summary")
					}
					comment := review.Comments[0]
					if comment.Path != "palette.go" || comment.Line != 8 || comment.Side != "RIGHT" || comment.Body != plan.Threads[0].Body {
						t.Fatal("unexpected inline finding")
					}
					if tc.threadFailure {
						http.Error(w, private, http.StatusForbidden)
						return
					}
					inline = append(inline, github.Comment{
						ID: 73, Body: comment.Body, Path: comment.Path, OriginalLine: comment.Line, Side: "RIGHT", OriginalCommitID: review.CommitID,
						User: appUser, Via: app,
					})
					_ = json.NewEncoder(w).Encode(map[string]int{"id": 72})
				default:
					t.Fatal("unexpected publication endpoint")
				}
			})}
			f.runner.publishRestrictedReport(t.Context(), f.job, &f.pr, &f.repo, &f.out)
			after, text := gateResult("high", f.out)
			if grants != tc.grants || summaries != tc.summaries || reviews != tc.reviews || f.out.Status != tc.status ||
				f.out.Posted != 0 || check != after || summary != text || strings.Contains(f.out.Message, private) {
				t.Fatalf("grants=%d summaries=%d reviews=%d status=%s gate=%s", grants, summaries, reviews, f.out.Status, after)
			}
			receipt := f.out.GitHubReport
			if tc.name == "revoked during grant" {
				if receipt != nil {
					t.Fatal("published after policy revocation")
				}
				return
			}
			if receipt == nil || receipt.Mode != "threads" || receipt.Failed != tc.failed ||
				receipt.ThreadFailure != tc.threadFailure || receipt.SyncedAt != nil {
				t.Fatalf("unexpected report receipt %+v", receipt)
			}
			if tc.failed {
				if receipt.URL != "" || len(receipt.Threads) != len(inline) {
					t.Fatal("failed delivery lost confirmed links or claimed unconfirmed links")
				}
				return
			}
			if receipt.URL != "https://github.com/Synthetic/Palette/pull/7#issuecomment-42" ||
				strings.Contains(f.out.Message, "Findings stay local") || strings.Contains(f.out.Message, "Findings remain in Argus") {
				t.Error("missing GitHub summary link or stale delivery message")
			}
			if tc.threadFailure {
				if len(receipt.Threads) != 0 || !strings.Contains(f.out.Message, "inline comments") {
					t.Error("failed inline review was not distinguished from a delivered summary")
				}
				return
			}
			if receipt.Shown != 1 || receipt.Withheld != 1 || len(receipt.Threads) != 1 ||
				receipt.Threads[0].Index != 0 || !strings.HasSuffix(receipt.Threads[0].URL, "#discussion_r73") {
				t.Fatalf("missing confirmed inline review %+v", receipt)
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
	if !reflect.DeepEqual(out.GitHubReport, &GitHubReport{Mode: "findings", Failed: true}) ||
		strings.Contains(out.Message, "published") || strings.Count(out.Message, "Could not confirm") != 1 {
		t.Fatal("failure receipt retained private details or stale messages")
	}
	for range 2 {
		out.RecordGitHubReport(ok)
	}
	if out.Status != "partial" || out.GateConclusion != "action_required" || out.Message != success ||
		!strings.HasPrefix(success, "Incomplete review.") || strings.Count(success, "published") != 1 || !reflect.DeepEqual(out.GitHubReport, &ok) {
		t.Fatal("repeated publication changed the verdict or duplicated the delivery message")
	}
}

func TestRecordGitHubReportKeepsConfirmedThreads(t *testing.T) {
	out := Outcome{Status: "partial", Message: "Incomplete review. Findings stay local.", GateConclusion: "action_required"}
	receipt := GitHubReport{
		Mode: "threads", URL: "https://github.com/o/r/pull/1#issuecomment-2", ThreadFailure: true,
		Threads: []GitHubThread{{Index: 1, URL: "https://github.com/o/r/pull/1#discussion_r73"}},
	}
	for range 2 {
		out.RecordGitHubReport(receipt)
	}
	if !reflect.DeepEqual(out.GitHubReport, &receipt) || strings.Count(out.Message, "inline comments") != 1 {
		t.Fatal("partial delivery lost confirmed links or duplicated its warning")
	}
	receipt.Failed = true
	out.RecordGitHubReport(receipt)
	if !reflect.DeepEqual(out.GitHubReport, &receipt) || strings.Contains(out.Message, "published") {
		t.Fatal("ambiguous delivery lost confirmed links or claimed success")
	}
	receipt.Failed, receipt.ThreadFailure = false, false
	receipt.Threads[0].Resolved, receipt.Threads[0].Replies = true, 2
	when := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	receipt.SyncedAt = &when
	out.RecordGitHubReport(receipt)
	receipt.Threads[0].Replies = 3
	when = time.Time{}
	got := out.GitHubReport
	if got.SyncedAt == nil || got.SyncedAt.IsZero() || len(got.Threads) != 1 || got.Threads[0].Replies != 2 ||
		out.Message != "Incomplete review. Report published on GitHub." || out.GateConclusion != "action_required" {
		t.Fatal("delivery receipt retained mutable caller data or replaced the review outcome")
	}
}
