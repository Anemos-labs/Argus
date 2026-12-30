package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestDiscussionContextInAssignedLiveEvidence(t *testing.T) {
	d, dir, base, head := changeHistory(t, map[string]string{
		"price.ts":         "export const amount = 2;\n",
		"tax.ts":           "export const vat = 4;\n",
		"examples/copy.ts": "export const copy = 4;\n",
	})
	j := webhook.Job{Repo: "demo/store", Number: 37}
	out := Outcome{Head: head, Base: base, Restricted: true}
	out.Memory.Context = "local project note"
	cfg := Config{FileOnly: true, DiscussionContext: true, FixturePaths: []string{"examples/**"}}
	reads := 0
	cfg.readDecisions = func(ctx context.Context, repo string, pr int) ([]github.ReviewDecision, error) {
		if _, ok := ctx.Deadline(); !ok || repo != j.Repo || pr != j.Number {
			t.Fatal("wrong discussion scope")
		}
		reads++
		rows := []github.ReviewDecision{
			{Root: 1, Path: "price.ts", Line: 1, Title: "Incorrect rounding", Reply: "Intentional: Round every order down."},
			{Root: 2, Path: "tax.ts", Line: 2, Outdated: true, Reply: "Fixed: Regional tax is configurable."},
			{Root: 3, Path: "extras.ts", Reply: "Fixed: Removed another path."},
			{Root: 4, Path: "examples/copy.ts", Reply: "Intentional: Excluded fixture content."},
			{Root: 5, Path: "price.ts", Line: 18, Reply: "Intentional: Skip the older root."},
			{Root: 6, Path: "price.ts", Line: 15, Reply: "Intentional: A second file hint."},
			{Root: 7, Path: "price.ts", Line: 1, Title: "www.example.org", Reply: "Fixed: Unsafe title here."},
		}
		for i, text := range []string{"www.example.org", "a@example.org", "/home/synthetic/src", strings.Repeat("4x", 32), "special\ncontrol", "bad\u200dcontrol", "bad" + " token" + "=value"} {
			rows = append(rows, github.ReviewDecision{Root: 100 + int64(i), Path: "price.ts", Line: 1, Reply: "Intentional: Never include this " + text})
		}
		return rows, nil
	}
	cfg = cfg.forReview(&out)
	r := cfg.live
	r.scope(d, d.Pieces)
	r.loadDecisions(t.Context(), cfg, j, d)
	r.loadDecisions(t.Context(), cfg, j, d)
	if reads != 1 || len(r.decisions) != 3 || r.decisions[0].root != 1 || !r.counts.DiscussionLimited {
		t.Fatalf("got %d reads, %d decisions, counts %+v", reads, len(r.decisions), r.counts)
	}
	for range 2 {
		for _, p := range d.Pieces {
			text, err := cfg.buildEvidence(t.Context(), dir, base, head, p, &out)
			if err != nil || !strings.Contains(text, p.Context) {
				t.Fatal("lost diff", err)
			}
			for _, excluded := range []string{"Unsafe title", "the older root", "Never include this", "local project note", "Removed another", "Excluded fixture"} {
				if strings.Contains(text, excluded) {
					t.Fatal("unsafe or unrelated text included")
				}
			}
			price, tax := p.Files[0].Path == "price.ts", p.Files[0].Path == "tax.ts"
			if strings.Contains(text, "Incorrect rounding") != price || strings.Contains(text, "Round every order") != price ||
				strings.Contains(text, "second file hint") != price || strings.Contains(text, "Regional tax") != tax ||
				strings.Contains(text, "\"outdated\":true") != tax || strings.Contains(text, "\"line\":2,") {
				t.Fatal("wrong context for", p.Files[0].Path)
			}
		}
	}
	if out.Sources == nil || out.Sources.Decisions != 3 || !out.Sources.DiscussionEnabled || out.Sources.DiscussionUnavailable {
		t.Fatal("retries must not inflate discussion counts", out.Sources)
	}
	raw, err := json.Marshal(out)
	if err != nil || strings.Contains(string(raw), "Regional tax") || strings.Contains(string(raw), "Incorrect rounding") {
		t.Fatal("retained prior thread text")
	}
	for _, p := range d.Pieces {
		if text, ids := r.decisionContext(p, len(decisionGuide)+2); text != "" || len(ids) != 0 {
			t.Fatal("partial record")
		}
		p.OmitExcerpts = true
		if text, _ := r.decisionContext(p, decisionBytes); text != "" {
			t.Fatal("retried a source-free pass with a discussion")
		}
	}
}

func TestDiscussionReadIsOptionalAndIndependentOfVerification(t *testing.T) {
	d, dir, base, head := changeHistory(t, map[string]string{"price.ts": "export const amount = 2;\n"})
	for _, tc := range []struct {
		label                           string
		on, fail, change, cancel, moved bool
	}{
		{label: "default"},
		{label: "available", on: true},
		{label: "incomplete snapshot", on: true, fail: true},
		{label: "disabled during read", on: true, change: true},
		{label: "push during read", on: true, moved: true},
		{label: "interrupted", on: true, cancel: true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reads, calls := 0, 0
			rn := Runner{Cfg: Config{DiscussionContext: tc.on, FileOnly: true}, PolicyCurrent: func() bool { return !tc.change }}
			rn.Cfg.readDecisions = func(context.Context, string, int) ([]github.ReviewDecision, error) {
				reads++
				if tc.moved {
					return nil, errDiscussionRevision
				}
				if tc.cancel {
					cancel()
				}
				rows := []github.ReviewDecision{{Root: 11, Path: "price.ts", Reply: "Fixed: The total includes discounts."}}
				if tc.fail {
					return rows, errors.New("internal failure description")
				}
				return rows, nil
			}
			out := Outcome{Head: head, Base: base, Restricted: true}
			job := webhook.Job{Repo: "demo/shop", Number: 9}
			report, err := rn.reviewPasses(ctx, dir, "", base, job, d, &out, func(string) {}, func(ctx context.Context, cfg Config, src, _, b, h, _ string, part *Outcome, p *changes.Diff) (*Report, harness.Stats, error) {
				calls++
				text, err := cfg.buildEvidence(ctx, src, b, h, *p, part)
				if err != nil || cfg.readDecisions != nil || strings.Contains(text, "The total includes discounts") != (tc.on && !tc.fail) || strings.Contains(text, "internal failure") {
					t.Fatal("unexpected evidence", err)
				}
				return &Report{Phase: "done", Base: b, Commit: h, Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}}, harness.Stats{}, nil
			})
			if (reads == 1) != tc.on || reads > 1 {
				t.Fatal("unexpected lookup count", reads)
			}
			if tc.change || tc.cancel || tc.moved {
				if calls != 0 || report != nil || errors.Is(err, context.Canceled) != tc.cancel {
					t.Fatal("started work after authorization changed or cancellation")
				}
				return
			}
			if err != nil || calls != 1 || !complete(report) || out.Coverage.Verified != 1 || out.Sources == nil || out.Sources.DiscussionEnabled != tc.on || out.Sources.DiscussionUnavailable != tc.fail {
				t.Fatal("optional read changed verification", err, out.Sources)
			}
		})
	}
}

func TestDiscussionBoundsAndOmissions(t *testing.T) {
	d := passFixture(40, 8)
	var rows []github.ReviewDecision
	for i, f := range d.Files {
		rows = append(rows, github.ReviewDecision{Root: int64(i + 1), Path: f.Path, Reply: fmt.Sprintf("Fixed: Round total order %d down.", i)})
	}
	cfg := Config{DiscussionContext: true}
	cfg.readDecisions = func(context.Context, string, int) ([]github.ReviewDecision, error) { return rows, nil }
	j := webhook.Job{Repo: "demo/store", Number: 1}
	r := &reviewContext{}
	r.scope(d, d.Pieces[:39])
	r.loadDecisions(t.Context(), cfg, j, d)
	if len(r.decisions) != decisionLimit || r.decisions[0].root != 39 || !r.counts.DiscussionLimited {
		t.Fatal("failed to prioritize admitted paths")
	}
	cfg.readDecisions = func(context.Context, string, int) ([]github.ReviewDecision, error) {
		t.Fatal("unnecessary lookup")
		return nil, nil
	}
	for _, job := range []webhook.Job{j, {Repo: j.Repo}, {Number: 37}} {
		r := &reviewContext{}
		if job != j {
			r.scope(d, d.Pieces)
		}
		r.loadDecisions(t.Context(), cfg, job, d)
	}
}
