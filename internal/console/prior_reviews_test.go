package console

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func TestEarlierDiscussionCandidatesArePrivateAndProjectScoped(t *testing.T) {
	prior := deltaRun(1, deltaFinding(1, 18))
	prior.Posted = 1
	prior.Feedback = []FindingFeedback{{Index: 0, Outcome: "incorrect", UpdatedAt: *prior.FinishedAt}}
	p := Project{ID: prior.ProjectID, Repo: prior.Repo, Policy: Policy{DiscussionContext: true, MergedDiscussions: true}}
	before := prior.FinishedAt.Add(time.Second)
	read := func(p Project, r Run) []review.PriorReview {
		return priorReviews([]Run{r}, p, 25, "main", false, before)
	}
	got := read(p, prior)
	if len(got) != 1 || len(got[0].Anchors) != 1 || got[0].Anchors[0].Key != prior.Findings[0].AnchorKey || got[0].Number != prior.Number {
		t.Fatal("missing prior observation")
	}
	for _, v := range []any{got[0], got[0].Anchors[0]} {
		if wire, err := json.Marshal(v); err != nil || string(wire) != "{}" {
			t.Fatal("an anchor could be serialized")
		}
	}
	for name, edit := range map[string]func(*Project, *Run){
		"same PR":                        func(_ *Project, r *Run) { r.Number = 25 },
		"same repo another installation": func(_ *Project, r *Run) { r.ProjectID = "9-45" },
		"renamed":                        func(p *Project, _ *Run) { p.Repo = "demo/store" },
		"other policy":                   func(p *Project, _ *Run) { p.MergedDiscussions = false },
		"disabled":                       func(p *Project, _ *Run) { p.DiscussionContext = false },
		"other origin":                   func(_ *Project, r *Run) { r.Restricted = true },
		"other target":                   func(_ *Project, r *Run) { r.BaseRef = "next" },
		"never published":                func(_ *Project, r *Run) { r.Posted = 0 },
		"missing evidence":               func(_ *Project, r *Run) { r.SummaryComplete = false },
		"advisory":                       func(_ *Project, r *Run) { r.Unresolved = 1 },
		"partial":                        func(_ *Project, r *Run) { r.Status = "partial" },
		"unavailable":                    func(_ *Project, r *Run) { r.FinishedAt = nil },
		"concurrent":                     func(_ *Project, r *Run) { after := before.Add(time.Second); r.FinishedAt = &after },
		"over limit":                     func(_ *Project, r *Run) { r.UnsavedFindings = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg, r := p, prior
			edit(&cfg, &r)
			if len(read(cfg, r)) != 0 {
				t.Fatal("ineligible candidate")
			}
		})
	}
	prior.Restricted = true
	prior.Posted = 0
	prior.GitHubReport = &review.GitHubReport{Mode: "threads", Threads: []review.GitHubThread{{Index: 0}}}
	if got := priorReviews([]Run{prior}, p, 25, "main", true, before); len(got) != 1 || !got[0].Restricted {
		t.Fatal("missing restricted review with linked discussions")
	}
}
