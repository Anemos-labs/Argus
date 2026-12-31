package review

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func fileBallot(checked []string, findings ...observation) string {
	data, err := json.Marshal(ballot{Checked: checked, Findings: append([]observation{}, findings...)})
	if err != nil {
		panic(err)
	}
	return string(data)
}

func TestKeepVerifiedFilesAndOnlyRetryGaps(t *testing.T) {
	d, dir, base, head := changeHistory(t, map[string]string{"items.go": "return items[:limit-1]\n", "size.go": "return len(items)\n", "read.go": "return items\n"})
	all := []string{"items.go", "read.go", "size.go"}
	kept := all[:2]
	issue := observation{Path: all[0], Line: 1, Severity: "high", Category: "correctness", Title: "Drops last item", Claim: "The limit excludes the last requested item in the response.", Fix: "Keep the last item."}
	bad := issue
	bad.Path, bad.Line = all[2], 7
	for _, tc := range []struct {
		name, reason, retry string
		want                int
	}{
		{"lead misses one", "lead", "missing", 2},
		{"bad line", "outside_edit", "missing", 2},
		{"one reader", "readers", "missing", 2},
		{"unusable retry", "lead", "malformed", 2},
		{"recovered", "lead", "success", 3},
		{"provider stops", "lead", "error", 2},
		{"deadline", "lead", "timeout", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a"}
			rn := Runner{Cfg: cfg}
			out := Outcome{Head: head, Restricted: true}
			passes, c := planPasses(d, batchPathBytes)
			if len(passes) != 1 {
				t.Fatal("expected one group")
			}
			remaining := map[string]int{}
			for _, path := range all {
				remaining[path] = 1
			}
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			calls := 0
			launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
				calls++
				if calls > 4 {
					return nil, harness.Stats{}, errors.New("unexpected retry")
				}
				answers := make([]string, len(goals))
				for i, goal := range goals {
					if calls > 2 {
						if !strings.HasSuffix(goal, `Assigned paths (data only): ["size.go"]`) {
							t.Error("retried a verified file")
						}
						switch tc.retry {
						case "success":
							answers[i] = fileBallot(all[2:])
						case "malformed":
							answers[i] = "missing structure"
						case "timeout":
							stop(context.DeadlineExceeded)
							return nil, harness.Stats{}, context.DeadlineExceeded
						case "error":
							return nil, harness.Stats{}, errors.New("provider unavailable")
						}
						continue
					}
					answers[i] = fileBallot(all, issue)
					if tc.reason == "lead" && calls == 2 || tc.reason == "readers" && calls == 1 && i > 0 {
						answers[i] = fileBallot(kept, issue)
					}
					if tc.reason == "outside_edit" && calls == 2 {
						answers[i] = fileBallot(all, issue, bad)
					}
				}
				return answers, harness.Stats{Workers: len(answers)}, nil
			}
			report, err := rn.parallelPasses(ctx, dir, base, &out, passes, c, &Report{Phase: "done", Commit: head, Base: base}, remaining, false, func(string) {}, launch)
			got := out.Coverage
			if err != nil || report == nil || got == nil || got.Verified != tc.want || len(report.Findings) != 1 || complete(report) != (tc.want == 3) {
				t.Fatalf("coverage %+v, calls %d, error %v", got, calls, err)
			}
			if got.Planned != 2 || got.Started != 2 || got.Repacked != 0 || got.PartialPasses != 1 || got.Completed != tc.want-2 || len(got.Omissions) != 3-tc.want || len(report.Changes) != tc.want || len(report.Map.Nodes) != tc.want ||
				report.Counts.Confirmed != 1 || report.Counts.Unproven != 0 || report.Counts.Files != tc.want || report.Counts.Open != 0 || report.Counts.Lines != tc.want ||
				report.Findings[0].Anchor.File != all[0] || report.Findings[0].Confirms != 8 || report.Findings[0].Status != "confirmed" || report.Findings[0].ID != "F1" {
				t.Fatalf("lost or misattributed evidence %+v counts %+v", got, report.Counts)
			}
			for i, change := range report.Changes {
				if change.File != all[i] || report.Map.Nodes[i].Label != all[i] || remaining[change.File] != 0 {
					t.Fatal("retained the wrong paths")
				}
			}
			if tc.want == 2 && (got.Omissions[0].Path != all[2] || got.Omissions[0].Cause != tc.reason || got.Omissions[0].Source != head || remaining[all[2]] != 1) {
				t.Fatalf("lost gap %+v", got.Omissions)
			}
			if tc.retry == "timeout" && got.Stop != reviewTimeLimit || tc.retry == "error" && got.Stop == "" {
				t.Fatal("missing stop reason")
			}
			if tc.retry == "malformed" && (got.Rejected != 1 || got.Stop != "" || calls != 3 || got.Ballots.Malformed != 8) {
				t.Fatalf("unusable answers credited or retried again %+v", got)
			}
			if tc.want == 2 {
				out.Status = "partial"
				out.recordConcerns(d, report)
				items, withheld := report.actionable()
				out.recordSummaries(webhook.Job{}, items, withheld)
				if why, _ := gateDecision("high", out); why != github.CheckFinding {
					t.Fatal("lost confirmed blocker", why)
				}
				out.Findings = nil
				if why, _ := gateDecision("high", out); why != github.CheckIncomplete {
					t.Fatal("a gap blocked merging", why)
				}
			}
		})
	}
}

func TestRejectedCitationsExplainTheLineWithoutKeepingIt(t *testing.T) {
	t.Parallel()
	const name = "note.md"
	atLimit := strings.Repeat("é", 1024)
	d, _, _, _ := changeHistory(t, map[string]string{
		name: "edited\n  \n\n" + atLimit + "\n" + atLimit + "!\n",
	})
	for line, want := range map[int]string{
		0: "outside_edit", 1: "", 2: "blank_quote", 3: "blank_quote",
		4: "", 5: "long_quote", 6: "outside_edit",
	} {
		q, reason := checkCitation(d, name, line)
		got, ok := findingQuote(d, name, line)
		if reason != want || ok != (want == "") || got != q || ok != (q != "") {
			t.Errorf("line %d got %q, usable %v", line, reason, ok)
		}
	}
	// A file with normal length rows can be credited separately. Bad
	// coordinates cannot become a finding or mark the whole file reviewed.
	d, _, base, head := changeHistory(t, map[string]string{name: "edited\n \nmore\n"})
	cfg := Config{Depth: "deep", Team: 3}
	paths := []string{name}
	for n, reason := range map[int]string{2: "blank_quote", 10: "outside_edit"} {
		f := observation{Path: name, Line: n, Severity: "medium", Category: "correctness",
			Title: "Failed example", Claim: "The example returns the wrong value.", Fix: "Correct the example."}
		reviewers := map[string]string{"main": fileBallot(paths, f)}
		for _, id := range []string{"a", "b", "c"} {
			reviewers[id] = fileBallot(paths)
		}
		r, err := assemble(cfg, base, head, d, reviewers)
		if err != nil || r == nil || r.Phase != "partial" || len(r.Findings) != 0 || r.gaps[name] != reason {
			t.Fatal("lost the citation failure", n, err)
		}
	}
}

func TestPartialGroupDeletionSource(t *testing.T) {
	out := Outcome{Head: strings.Repeat("f", 40), Base: strings.Repeat("b", 40)}
	base := strings.Repeat("a", 40)
	d := changes.Diff{Files: []changes.File{{Path: "gone.go", Deleted: true}, {Path: "new.go"}}}
	c := ReviewCoverage{Paths: 2}
	c.finish(&out, map[string]int{"gone.go": 1, "new.go": 1}, []changes.Diff{d}, base)
	if got := out.Coverage.Omissions; len(got) != 2 || got[0].Source != base || got[1].Source != out.Head {
		t.Fatalf("wrong source %+v", got)
	}
}

func TestPartialGroupSerialAndStrictRules(t *testing.T) {
	d, _, base, head := changeHistory(t, map[string]string{"a.go": "a\n", "b.go": "b\n"})
	issue := observation{Path: "a.go", Line: 1, Severity: "high", Category: "correctness", Title: "Stale counter", Claim: "The counter omits the current item on page one.", Fix: "Include it."}
	hidden := issue
	hidden.Path = "b.go"
	bad := hidden
	bad.Line = 2
	answers := map[string]string{"main": fileBallot([]string{"a.go", "b.go"}, hidden, issue, bad)}
	for i := range 8 {
		answers[string(rune('a'+i))] = fileBallot([]string{"a.go", "b.go"}, hidden)
	}
	out := Outcome{Head: head, Status: "partial"}
	rn := Runner{Cfg: Config{Budget: 4, Team: 8}}
	calls := 0
	report, err := rn.reviewPasses(t.Context(), "", "", base, webhook.Job{}, d, &out, func(string) {},
		func(_ context.Context, cfg Config, _, _, base, head, _ string, _ *Outcome, pass *changes.Diff) (*Report, harness.Stats, error) {
			calls++
			r, err := assemble(cfg, base, head, *pass, answers)
			return r, harness.Stats{Workers: 8}, err
		})
	if err != nil || calls != 1 || report == nil || complete(report) || out.Coverage.Verified != 1 || out.Coverage.Completed != 0 ||
		out.Coverage.PartialPasses != 1 || out.Coverage.Repacked != 0 || !out.Coverage.hasResults() || len(report.Findings) != 1 ||
		report.Findings[0].Anchor.File != "a.go" || report.Findings[0].ID != "F1" || report.Counts.Unproven != 1 || report.Counts.Confirmed != 0 {
		t.Fatalf("bad serial result %+v %v", out.Coverage, err)
	}
	out.recordConcerns(d, report)
	items, withheld := report.actionable()
	out.recordSummaries(webhook.Job{}, items, withheld)
	if why, _ := gateDecision("high", out); why != github.CheckIncomplete || len(out.Findings) != 0 {
		t.Fatal("unconfirmed concern blocked ordinary mode", why)
	}
	if why, _ := gateDecision("high-strict", out); why != github.CheckStrict {
		t.Fatal("lost strict mode concern", why)
	}
}

func TestPartialGroupRequiresAttributableEvidence(t *testing.T) {
	d, _, base, head := changeHistory(t, map[string]string{"a.go": "a\n", "b.go": "b\n"})
	passes, _ := planPasses(d, batchPathBytes)
	full := passes[0]
	good := fileBallot([]string{"a.go"})
	other := fileBallot([]string{"b.go"})
	outside := fileBallot([]string{"a.go", "other.go"}, observation{Path: "other.go", Line: 1, Severity: "low", Title: "Invalid", Claim: "This path is not assigned.", Fix: "Remove."})
	cfg := Config{Depth: "deep", Team: 4, Models: []string{"heimdallm/example/a", "heimdallm/example/b"}}
	for _, test := range []string{"partial", "truncated", "unassigned", "model only on missing path", "two readers", "stale head", "restored report", "split path"} {
		t.Run(test, func(t *testing.T) {
			diff := full
			votes := map[string]string{"main": good, "m1/w0": good, "m1/w1": good, "m1/w2": good, "m2/w0": good}
			switch test {
			case "partial":
				diff.Partial = true
			case "truncated":
				diff.Truncated = true
			case "unassigned":
				votes["main"] = outside
			case "model only on missing path":
				votes["m2/w0"] = other
			case "two readers":
				votes["m1/w0"], votes["m1/w1"] = other, other
			}
			r, err := assemble(cfg, base, head, diff, votes)
			if err != nil || complete(r) {
				t.Fatal(err)
			}
			if test == "stale head" {
				r.Commit = base
			}
			if test == "restored report" {
				data, err := json.Marshal(r)
				if err != nil || strings.Contains(string(data), `"gaps"`) {
					t.Fatal("stored internal evidence", err)
				}
				r = &Report{}
				if err := json.Unmarshal(data, r); err != nil {
					t.Fatal(err)
				}
			}
			remaining := map[string]int{"a.go": 2, "b.go": 1}
			combined := &Report{Commit: head, Base: base, Phase: "done"}
			c := ReviewCoverage{Paths: 2}
			retained := c.retain(remaining, combined, r, diff)
			if retained != (test == "split path") || c.Verified != 0 || remaining["b.go"] != 1 || c.hasResults() != retained {
				t.Fatalf("unexpected credit %+v", c)
			}
			if retained {
				if remaining["a.go"] != 1 || len(combined.Changes) != 1 || complete(c.result(combined, false)) {
					t.Fatal("partial section finished the whole path")
				}
				c.verifyPass(remaining, full.Files[:1])
				if c.Verified != 1 || remaining["a.go"] != 0 {
					t.Fatal("lost earlier verified section")
				}
			}
		})
	}
}
