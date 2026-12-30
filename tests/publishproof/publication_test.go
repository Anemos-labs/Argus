package publishproof

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/review"
)

func TestPublicationAndCheckPrecedence(t *testing.T) {
	h := generate(t)
	high := ballots{severity: "high"}
	low := ballots{severity: "low"}
	// Each row specifies an observable result independently of gateResult.
	// Mixed conditions make the order of the checks observable too.
	for _, tc := range []struct {
		name, gate           string
		votes                ballots
		supply, manual, rule bool
		status, check        string
		posted               int
	}{
		{"gate disabled", "off", high, false, false, false, "completed", "", 1},
		{"no finding", "all", ballots{}, false, false, false, "completed", "success", 0},
		{"confirmed high", "high", high, false, false, false, "completed", "failure", 1},
		// Severity alone permits this finding. Every open discussion
		// independently blocks until a maintainer explains and resolves it.
		{"open low finding below threshold", "high", low, false, false, false, "completed", "action_required", 1},
		{"low meets threshold", "all", low, false, false, false, "completed", "failure", 1},
		{"advisory high", "high", ballots{severity: "high", split: true}, false, false, false, "completed", "success", 0},
		{"advisory medium", "all", ballots{severity: "medium", split: true}, false, false, false, "completed", "success", 0},
		{"strict high", "high-strict", ballots{severity: "high", split: true}, false, false, false, "completed", "action_required", 0},
		{"strict medium", "all-strict", ballots{severity: "medium", split: true}, false, false, false, "completed", "action_required", 0},
		{"strict below threshold", "high-strict", ballots{severity: "medium", split: true}, false, false, false, "completed", "success", 0},
		{"advisory with a dependency edit", "all", ballots{severity: "high", split: true}, true, false, false, "completed", "success", 0},
		{"strict with a dependency edit", "all-strict", ballots{severity: "high", split: true}, true, false, false, "completed", "action_required", 0},
		{"advisory with unmet rule", "high", ballots{severity: "high", split: true}, false, false, true, "completed", "failure", 0},
		{"unresolved below threshold", "high", ballots{severity: "medium", split: true}, false, false, false, "completed", "success", 0},
		// All readers and the lead reviewed the code. Only package.json
		// is missing. Its gap cannot erase the code finding or add a veto.
		{"incomplete with rule", "high", ballots{severity: "high", partial: true}, true, false, true, "partial", "failure", 1},
		{"incomplete confirmed high", "high", ballots{severity: "high", partial: true}, true, false, false, "partial", "failure", 1},
		{"incomplete nonblocking", "high", ballots{partial: true}, true, false, false, "partial", "neutral", 0},
		{"incomplete advisory", "all", ballots{severity: "high", partial: true, split: true}, true, false, false, "partial", "neutral", 0},
		{"incomplete strict", "all-strict", ballots{severity: "high", partial: true, split: true}, true, false, false, "partial", "action_required", 0},
		{"rule with dependency edit", "high", ballots{}, true, false, true, "completed", "failure", 0},
		{"automatic dependency finding", "high", high, true, false, false, "completed", "failure", 1},
		{"automatic dependency edit", "high", ballots{}, true, false, false, "completed", "success", 0},
		{"manual dependency review still checks finding", "high", high, true, true, false, "completed", "failure", 1},
		{"manual dependency review still checks rule", "all", ballots{}, true, true, true, "completed", "failure", 0},
		{"manual dependency review", "all", ballots{}, true, true, false, "completed", "success", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := h.trial(t, tc.supply, tc.votes)
			f.runner.Cfg.Gate = tc.gate
			if tc.rule {
				f.runner.Cfg.Rules = []policy.Rule{{Name: "paint-rule", When: path, Require: "tests/**"}}
			}
			if tc.manual {
				f.approve(false)
			}
			out := f.runner.Run(t.Context(), f.job)
			f.api.verify(t, out, tc.status, tc.check, tc.posted)
			if tc.votes.partial {
				c := out.Coverage
				if c == nil || c.Verified != 1 || c.Paths != 2 || c.Completed != 0 || c.PartialPasses != 1 ||
					len(c.Omissions) != 1 || c.Omissions[0].Path != "package.json" || c.Omissions[0].Cause != "readers" ||
					c.Omissions[0].Source != out.Head || out.SummaryComplete || len(out.CompareChecks()) != 0 {
					t.Fatalf("incorrect partial release evidence %+v", c)
				}
				if len(f.api.walks) == 0 {
					t.Fatal("missing partial walkthrough")
				}
				last := f.api.walks[len(f.api.walks)-1]
				if !strings.Contains(last, "**Partial review**") || !strings.Contains(last, "Argus verified 1 of 2 changed files") ||
					!strings.Contains(last, "1 verified section") || strings.Contains(last, "1/1 section reviewed") ||
					!strings.Contains(last, path) || strings.Contains(last, "package.json") || strings.Contains(last, title) != (tc.posted == 1) {
					t.Fatal("partial walkthrough lost the verified scope or named an unverified file")
				}
			}
			if tc.status == "completed" && tc.gate != "off" {
				if got := out.CompareChecks(); got[tc.gate] != tc.check || !strings.HasPrefix(out.Message, "This run ") {
					t.Fatalf("local policy or comparison disagrees with publication: %v", got)
				}
				g := out.DiscussionGate
				if g == nil || g.Unavailable || g.Total != tc.posted || g.Open != tc.posted || g.MissingReasons != tc.posted {
					t.Fatal("published findings must each require an explanation and resolution")
				}
			}
			if out.Restricted || out.Workers != 8 || (out.Unresolved > 0) != tc.votes.split || len(out.Findings) != tc.posted ||
				(len(out.PolicyFailures) > 0) != tc.rule || (len(out.SupplyChain) > 0) != tc.supply {
				t.Fatal("the expected evidence, categories or policy did not reach the outcome")
			}
			if len(f.api.walks) != 2 || !slices.Contains(f.api.grants, "pull_requests:write") || f.api.repoReads < 1 || f.api.prReads < 1 {
				t.Fatal("ordinary review omitted the initial and final status or the repository checks")
			}
		})
	}
}

// Compare the open low finding above with the same observation once
// addressed. Resolving it cannot waive a stricter severity policy.
func TestExplainedAndResolvedLowFinding(t *testing.T) {
	h := generate(t)
	for _, tc := range []struct{ policy, verdict string }{{"high", "success"}, {"all", "failure"}} {
		t.Run(tc.policy, func(t *testing.T) {
			f := h.trial(t, false, ballots{severity: "low"})
			f.runner.Cfg.Gate = tc.policy
			f.api.answered = true
			out := f.runner.Run(t.Context(), f.job)
			f.api.verify(t, out, "completed", tc.verdict, 1)
			g := out.DiscussionGate
			if g == nil || g.Unavailable || g.Total != 1 || g.Open != 0 || g.MissingReasons != 0 {
				t.Fatal("verified explanation and resolution were lost")
			}
		})
	}
}

func TestReleaseRequiresFreshRefsAndPolicy(t *testing.T) {
	h := generate(t)
	for name, change := range map[string]func(*trial){
		"new head":          func(f *trial) { f.api.pr.Head.SHA = h.supply },
		"new target commit": func(f *trial) { f.api.pr.Base.SHA = h.supply },
		"new target branch": func(f *trial) { f.api.pr.Base.Ref = "release/next" },
		"closed":            func(f *trial) { f.api.pr.State = "closed" },
		"draft":             func(f *trial) { f.api.pr.Draft = true },
		"fork":              func(f *trial) { f.api.pr.Head.Repo.ID++ },
		"unknown author":    func(f *trial) { f.api.pr.AuthorAssociation = "NONE" },
		"public":            func(f *trial) { f.api.repo.Private = false },
		"archived":          func(f *trial) { f.api.repo.Archived = true },
		"new default":       func(f *trial) { f.api.repo.DefaultBranch = "next" },
		"policy changed":    func(f *trial) { f.runner.PolicyCurrent = func() bool { return false } },
		"read denied":       func(f *trial) { f.api.failFinalRead = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := h.trial(t, false, ballots{severity: "high"})
			previous := f.runner.Progress
			changed := false
			f.runner.Progress = func(snapshot review.Outcome) {
				previous(snapshot)
				if snapshot.Workers == 8 && !changed {
					changed = true
					change(&f)
				}
			}
			out := f.runner.Run(t.Context(), f.job)
			status, check := "skipped", "cancelled"
			if name == "read denied" {
				status, check = "failed", "neutral"
			}
			f.api.verify(t, out, status, check, 0)
			if !changed || out.Workers != 8 || len(out.Findings) != 0 || f.api.prReads != 2 {
				t.Fatal("the completed worker evidence did not pass through the final revision check")
			}
		})
	}
}

func TestCompletedReviewDoesNotClaimAnUnconfirmedCheck(t *testing.T) {
	h := generate(t)
	for _, supply := range []bool{false, true} {
		f := h.trial(t, supply, ballots{})
		if supply {
			f.approve(false)
		}
		f.api.denyFinish = true
		out := f.runner.Run(t.Context(), f.job)
		f.api.verify(t, out, "completed", "", 0)
		if out.CheckProblem != "finish" || out.CheckDecision != nil || out.Coverage == nil || out.Coverage.Verified == 0 {
			t.Fatal("check delivery failure must be visible without discarding verified work or claiming a decision")
		}
	}
}

func TestRestrictedDisposition(t *testing.T) {
	h := generate(t)
	for kind, restrict := range map[string]func(*recorder){
		"public":  func(a *recorder) { a.repo.Private = false },
		"fork":    func(a *recorder) { a.pr.Head.Repo.ID++ },
		"bot":     func(a *recorder) { a.pr.User = github.User{ID: 41, Type: "Bot", Login: "brush[bot]"} },
		"unknown": func(a *recorder) { a.pr.AuthorAssociation = "NONE" },
	} {
		t.Run(kind, func(t *testing.T) {
			for _, route := range []string{"automatic", "command", "wrong runtime", "changed approval", "approved", "approved gate off"} {
				t.Run(route, func(t *testing.T) {
					f := h.trial(t, false, ballots{severity: "high"})
					restrict(f.api)
					f.runner.Cfg.FileOnly = true
					// No service login is provided. An approved restricted path
					// must stop before entry to the pinned file-only launcher.
					f.runner.Cfg.ChatGPTFile = ""
					switch route {
					case "automatic":
					case "command":
						f.job.Reason, f.job.CommentID, f.job.Head = "command", 55, ""
					default:
						f.approve(true)
						if route == "wrong runtime" {
							f.runner.Cfg.FileOnly = false
						}
						if route == "changed approval" {
							f.job.Approval.BaseRef = "previous"
						}
						if route == "approved gate off" {
							f.runner.Cfg.Gate = "off"
						}
					}
					approved := strings.HasPrefix(route, "approved")
					objectsOnly := false
					f.runner.Progress = func(o review.Outcome) {
						if o.Map == nil {
							return
						}
						dir, err := filepath.Glob(filepath.Join(f.runner.Cfg.Work, "job-*", "src"))
						if err != nil || len(dir) != 1 {
							t.Fatal("missing object repository")
						}
						files, err := os.ReadDir(dir[0])
						objectsOnly = err == nil && len(files) == 1 && files[0].Name() == ".git" && files[0].IsDir()
					}
					out := f.runner.Run(t.Context(), f.job)
					status, check := "skipped", ""
					if approved {
						status = "failed"
						if route == "approved" {
							check = "neutral"
						}
					}
					f.api.verify(t, out, status, check, 0)
					if !out.Restricted || out.Workers != 0 || len(out.Findings) != 0 || out.Memory.Included != 0 ||
						objectsOnly != approved || slices.Contains(f.api.grants, "contents:read") != approved {
						t.Fatal("restricted decision did not govern the checkout and review")
					}
					if !approved && !slices.Equal(f.api.grants, []string{"pull_requests:read"}) {
						t.Fatal("unapproved review requested more than metadata and PR read permission")
					}
				})
			}
		})
	}
}
