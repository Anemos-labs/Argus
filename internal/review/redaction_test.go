package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestRedactedRowsNeverReturnAsAnchorsOrSearchResults(t *testing.T) {
	const visible = "export const amount = compute(0);"
	private := fmt.Sprintf("const %s = 'synthetic-value';", "password")
	d, dir, base, head := changeHistory(t, map[string]string{
		"amount.ts": visible + "\n" + private + "\nexport const total = amount;\n",
		"check.ts":  "import { amount } from './amount';\nuse(amount);\n",
		"same.ts":   "const other = 2;\n" + private + "\n",
	})
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 2 || c.Redacted != 2 || c.Excluded != 2 || c.Withheld != 0 || c.ReviewedInPart != 0 || c.ContextTrimmed != 0 {
		t.Fatal("wrong plan", c)
	}
	if v, ok := d.Quote("amount.ts", 2); !ok || v != private {
		t.Fatal("publication source was mutated")
	}
	ctx := t.Context()
	var live reviewContext
	live.scope(d, passes)
	if err := live.open(ctx, dir, head, nil, nil); err != nil {
		t.Fatal(err)
	}
	if live.library.Contains("amount.ts") || live.library.Contains("same.ts") || !live.library.Contains("check.ts") {
		t.Fatal("invalid search scope")
	}
	cfg := Config{FileOnly: true, Panel: true, Restricted: true, live: &live}
	for _, pass := range passes {
		if pass.OmitExcerpts && len(pass.Pieces) != 2 {
			t.Fatal("missing retry inputs")
		}
		for _, p := range append([]changes.Diff{pass}, pass.Pieces...) {
			text, err := cfg.buildEvidence(ctx, dir, base, head, p, &Outcome{Head: head, Base: base, Restricted: true})
			if err != nil || strings.Contains(text, "synthetic-value") || strings.Contains(text, "password") {
				t.Fatal("unsafe evidence", err)
			}
			if !p.OmitExcerpts {
				continue
			}
			if !strings.Contains(text, "Visible edits only.") || !strings.Contains(text, "\n[hidden]\n") {
				t.Fatal("gap lost")
			}
			for _, f := range p.Files {
				if _, ok := p.Quote(f.Path, 2); ok || !f.Redacted || !f.Evidence {
					t.Fatal("bad evidence restrictions")
				}
				if f.Path == "amount.ts" {
					if v, ok := p.Quote(f.Path, 1); !ok || v != visible || len(f.Lines) != 2 || f.Lines[1] != [2]int{3, 3} {
						t.Fatal("lost safe row or exposed hidden anchor")
					}
				}
			}
		}
	}
}

func TestRedactedPathNeedsEveryVisibleSectionAndNeverClaimsFullReview(t *testing.T) {
	body := strings.Repeat("export const value = read();\n", 950) + screenedDeclaration(t, "password", 42)
	d, dir, base, head := changeHistory(t, map[string]string{"example.ts": body})
	for _, limit := range []int{1, 3} {
		rn := Runner{Cfg: Config{Budget: 5}}
		out := Outcome{Base: base, Head: head, Restricted: true, Status: "partial"}
		job := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Passes: limit}}
		rep, err := rn.reviewPasses(t.Context(), dir, "", base, job, d, &out, func(string) {},
			func(_ context.Context, cfg Config, _, _, base, head, _ string, part *Outcome, p *changes.Diff) (*Report, harness.Stats, error) {
				if !p.OmitExcerpts || !p.Files[0].Redacted || strings.Contains(p.Context, "password") {
					t.Fatal("unfiltered pass")
				}
				return &Report{Phase: "done", Base: base, Commit: head, Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}}, harness.Stats{}, nil
			})
		c := out.Coverage
		if err != nil || c == nil || c.Planned != 2 || c.Completed != min(limit, 2) || c.Redacted != 1 || c.Excluded != 1 || c.Verified != 0 ||
			c.HasReviewedFiles() != (limit > 1) || c.ReviewedInPart != min(1, limit-1) || complete(rep) {
			t.Fatal("bad redaction coverage", c, err)
		}
		if len(c.Omissions) != 1 || c.Omissions[0].Line != 951 || c.Omissions[0].Reason != "redacted" {
			t.Fatal("lost local diagnostic")
		}
		saved, _ := json.Marshal(c)
		if strings.Contains(string(saved), "password") || strings.Contains(string(saved), "value = read") {
			t.Fatal("source persisted")
		}
		if limit == 1 {
			continue
		}
		// Generated Git IDs may contain the same digits as the hidden
		// line number. Moving the omission must leave every byte unchanged.
		moved, coverage := out, *c
		coverage.Omissions = []ReviewOmission{c.Omissions[0]}
		coverage.Omissions[0].Line = 7
		moved.Coverage = &coverage
		for _, mode := range []string{"summary", "findings"} {
			body, _, _, err := GitHubReportBody("o/r", 1, out, mode)
			if err != nil || !strings.Contains(body, "reviewed 1 file in part") || strings.Contains(body, "example.ts") {
				t.Fatal("wrong public disclosure", err)
			}
			if other, _, _, err := GitHubReportBody("o/r", 1, moved, mode); err != nil || other != body {
				t.Fatal("public report disclosed a hidden location", err)
			}
		}
		if out.coverageNotice() != "Partial review." {
			t.Fatal("restricted check leaked status details")
		}
		out.Restricted = false
		if !strings.Contains(out.coverageNotice(), "reviewed 1 file in part") {
			t.Fatal("missing coverage reason")
		}
		c.ReviewedInPart++
		if _, _, _, err := GitHubReportBody("o/r", 1, out, "summary"); err == nil {
			t.Fatal("invalid coverage accepted")
		}
	}
}

func TestNewFileStopsBeforeFirstMatchWhenEndIsUnclear(t *testing.T) {
	t.Parallel()
	const visible = "render(total);\n"
	field := "token"
	private := "const " + field + " = load(\n   'example-value');\n"
	closed := "const " + field + " = read();\n"
	for _, n := range []int{1, 2300} {
		for _, body := range []string{private, closed + strings.Repeat(visible, 2300) + private} {
			file := "panel.ts"
			source := strings.Repeat(visible, n) + body + strings.Repeat("after();\n", 2700)
			d, dir, _, head := changeHistory(t, map[string]string{file: source})
			passes, c := planPasses(d, batchPathBytes)
			if len(passes) == 0 || c.Excluded != 1 || c.Redacted != 1 || len(c.Omissions) != 1 || c.Omissions[0].Line != n+1 || c.Omissions[0].Cause != "tail" {
				t.Fatal("lost prefix or gap", c)
			}
			var live reviewContext
			live.scope(d, passes)
			if err := live.open(t.Context(), dir, head, nil, nil); err != nil || live.library.Contains(file) {
				t.Fatal("unfiltered file was searchable", err)
			}
			total := 0
			for _, group := range passes {
				if !group.OmitExcerpts || live.canSupport(group) {
					t.Fatal("wrong access for prefix")
				}
				for _, piece := range append([]changes.Diff{group}, group.Pieces...) {
					if !piece.Files[0].Redacted || strings.Contains(piece.Context, field) ||
						strings.Contains(piece.Context, "example-value") || strings.Contains(piece.Context, "after") {
						t.Fatal("hidden text in assignment")
					}
					if _, ok := piece.Quote(file, n+1); ok {
						t.Fatal("anchored a hidden assignment")
					}
					if _, ok := piece.Quote(file, n+3); ok {
						t.Fatal("anchored the hidden suffix")
					}
				}
				total += strings.Count(group.Context, visible)
			}
			if total != n {
				t.Fatalf("got %d visible rows, want %d", total, n)
			}
		}
	}
}

func TestPrefixStillRequiresNewFileAndWholeFileScreening(t *testing.T) {
	t.Parallel()
	field := "token"
	visible := "render(total);\n"
	addition := visible + "const " + field + " = load(\n 'example');\n"
	dir, base, head := replayHistory(t,
		replaySnapshot{"edit.ts": "export const id = 1;\n"},
		replaySnapshot{
			"edit.ts":         addition + "export const id = 1;\n",
			"late.ts":         addition + strings.Repeat(visible, 2700) + "// Bearer " + strings.Repeat("a", 20) + "\n",
			"other.ts":        addition + strings.Repeat(visible, 2700) + "notify('example" + "@example.invalid');\n",
			"data.yaml":       addition,
			"private/path.ts": addition,
		})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if p, c := planPasses(d, batchPathBytes); len(p) != 0 || c.Withheld != 5 || c.Redacted != 0 {
		t.Fatal("unsafe prefix", c)
	}
}

func TestRedactionWithholdsUnboundedValuesAndUnusableFiles(t *testing.T) {
	const safe = "handle(42);\n"
	field := "password"
	line := func(s string) string { return "const " + field + " = " + s + "\n" }
	files := map[string]string{
		"mixed.ts":        line("call([1));") + safe,
		"tuple.py":        line("'value',") + "'next'\n" + safe,
		"other.ts":        line("7;") + safe + "notify('example" + "@example.invalid');\n",
		"unfinished.js":   line("'sample;") + safe,
		"continuation.js": line("") + "'example';\n" + safe,
		"call.js":         line("create(0,") + "'example');\n" + safe,
		"template.ts":     line("\x60example\x60;") + safe,
		"join.ts":         line("'sample' +") + "'second';\n" + safe,
		"comment.ts":      line("value /* comment */;") + safe,
		"only.ts":         line("7;"),
		"config.yaml":     line("7;") + safe,
		"private/key.ts":  line("7;") + safe,
		"long.ts":         line("7;") + safe + "// Bearer " + strings.Repeat("a", 20) + "\n",
		"late.ts":         line("7;") + strings.Repeat(safe, 2300) + line("create(1,") + "'tail');\n",
	}
	d, _, _, _ := changeHistory(t, files)
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 0 || c.Redacted != 0 || c.Withheld != len(files) || c.HasReviewedFiles() {
		t.Fatal("should withhold entire file", c)
	}
}

func TestFirstHiddenLineCanPrecedeTheBlockingMatch(t *testing.T) {
	name := "widget.ts"
	initial := fmt.Sprintf("let %s: string;\n", "password")
	body := "draw();\n" + initial + "draw();\n" + fmt.Sprintf("const %s = read(\n  value);\n", "token")
	d, _, _, _ := changeHistory(t, map[string]string{name: body})
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 1 || len(c.Omissions) != 1 || c.Omissions[0].Line != 2 || c.Omissions[0].Cause != "tail" ||
		strings.Contains(passes[0].Context, "+3|") {
		t.Fatal("reported a later boundary than the withheld text", c)
	}
}
