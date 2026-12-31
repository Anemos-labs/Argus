package console

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func TestPreviousRevisionNeverSkipsAnInterveningReview(t *testing.T) {
	current := deltaRun(5)
	current.StartedAt = &current.CreatedAt
	first := deltaRun(1)
	first.Coverage = &review.ReviewCoverage{Paths: 2, Verified: 2}
	last := deltaRun(3, deltaFinding(5, 9))
	last.Coverage = &review.ReviewCoverage{Paths: 2, Verified: 2}
	elsewhere := deltaRun(4)
	elsewhere.ProjectID = "other"
	unrelated := deltaRun(4)
	unrelated.Number++
	later := deltaRun(6)
	future := current.StartedAt.Add(time.Minute)
	want := &review.ReviewRevision{ID: last.ID, Repo: last.Repo, Number: last.Number, Base: last.Base, BaseRef: last.BaseRef, Head: last.Head}
	history := []Run{later, current, elsewhere, unrelated, last, first}
	if got := previousRevision(history, &current); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	for _, invalidate := range []func(*Run){
		func(r *Run) { r.Status = "canceled" },
		func(r *Run) { r.Status = "partial" },
		func(r *Run) { r.Coverage = nil },
		func(r *Run) { r.Coverage = &review.ReviewCoverage{Paths: 3, Verified: 2} },
		func(r *Run) { r.Coverage = &review.ReviewCoverage{Paths: 2, Verified: 2, Stop: "stopped"} },
		func(r *Run) { r.FinishedAt = nil },
		func(r *Run) { r.FinishedAt = &future },
		func(r *Run) { r.Repo = "other/name" },
		func(r *Run) { r.BaseRef = "" },
	} {
		bad := last
		invalidate(&bad)
		if got := previousRevision([]Run{current, bad, first}, &current); got != nil {
			t.Fatal("read past gap", got)
		}
	}
	out := review.Outcome{SinceReview: &review.ReviewUpdate{From: first.Head}}
	withholdUnverifiedResults(&out)
	if out.SinceReview != nil {
		t.Fatal("unverified comparison")
	}
}

func TestPreviousRevisionClearedOnRemoval(t *testing.T) {
	old, prior, other, current := deltaRun(1), deltaRun(2), deltaRun(3), deltaRun(4)
	old.Head = prior.Head
	other.ProjectID = "another"
	current.SinceReview = &review.ReviewUpdate{RunID: prior.ID, From: prior.Head}
	db := catalog{Runs: []Run{current, other, prior, old}}
	db.prune()
	if db.Runs[0].SinceReview == nil {
		t.Fatal("lost the immediately preceding report")
	}
	next := db.clone()
	next.Runs = append(next.Runs[:2], next.Runs[3:]...)
	next.prune()
	if next.Runs[0].SinceReview != nil || db.Runs[0].SinceReview == nil {
		t.Fatal("relinked the comparison to an older run or changed the original catalog")
	}
	var later []Run
	for n := maxHistory + 2; n > 4; n-- {
		run := deltaRun(n)
		run.Number++
		later = append(later, run)
	}
	db.Runs = append(later, db.Runs...)
	db.prune()
	if got := db.run(current.ID); got == nil || got.SinceReview != nil || db.run(prior.ID) != nil {
		t.Fatal("comparison outlived an expired report")
	}
}

func comparisonPair() []Run {
	before := deltaRun(1, deltaFinding(1, 7), deltaFinding(2, 35), deltaFinding(3, 8))
	after := deltaRun(2, deltaFinding(1, 7), deltaFinding(2, 41), deltaFinding(4, 53))
	before.Findings[0].Title = "local-prior-title"
	before.Restricted, after.Restricted = true, true
	after.StartedAt = &after.CreatedAt
	before.Coverage = &review.ReviewCoverage{Paths: 2, Verified: 2}
	after.Coverage = &review.ReviewCoverage{Paths: 4, Verified: 4}
	after.SinceReview = &review.ReviewUpdate{RunID: before.ID, From: before.Head, Files: 4, Changed: 3}
	before.GitHubReport = &review.GitHubReport{Mode: "threads", Shown: 3, URL: "https://github.com/demo/shop/pull/19#issuecomment-8"}
	return []Run{after, before}
}

func TestLocationComparisonAcrossPublicationModes(t *testing.T) {
	t.Parallel()
	pair := comparisonPair()
	want := review.LocationChanges{New: 1, Same: 1, Moved: 1, PriorOnly: 1}
	now := &pair[0]
	check := func() {
		t.Helper()
		got := reportLocations(pair, now, now.Outcome)
		if got == nil || *got != want {
			t.Fatalf("unexpected comparison %v", got)
		}
	}
	check()
	var s Service
	s.db.Runs = pair
	out := s.publicationOutcome(now)
	original, _ := json.Marshal(now.Outcome)
	with, _ := json.Marshal(out)
	if string(original) != string(with) {
		t.Fatal("retained comparison")
	}
	for _, mode := range []string{"findings", "threads", "summary"} {
		var body string
		if mode == "threads" {
			plan, err := review.GitHubThreadPlan(now.Repo, now.Number, out)
			if err != nil {
				t.Fatal(err)
			}
			body = plan.Body
		} else {
			v, _, _, err := review.GitHubReportBody(now.Repo, now.Number, out, mode)
			if err != nil {
				t.Fatal(err)
			}
			body = v
		}
		for _, want := range []string{"1 new", "1 flagged again", "1 possible move", "1 no longer flagged", "doesn’t prove a fix", pair[1].Head + ".." + now.Head} {
			if !strings.Contains(body, want) {
				t.Error(mode, "missing", want)
			}
		}
		if strings.Contains(body, "local-prior-title") || strings.Contains(body, pair[1].Findings[0].AnchorKey) || (mode == "summary" && strings.Contains(body, "demo/labels.go")) {
			t.Fatal("exposed private or prior details")
		}
	}
	// At live publication the service has a running record and the
	// runner has the verified result. Neither record may be mutated.
	now.FinishedAt = nil
	now.Status = "running"
	check()
	now.Restricted = false
	pair[1].Restricted = false
	pair[1].GitHubReport = nil
	check()
}

func TestLocationComparisonNeedsUnambiguousAndPublicHistory(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func([]Run){
		"no continuity":           func(p []Run) { p[0].SinceReview = nil },
		"missing prior":           func(p []Run) { p[0].SinceReview.RunID = "missing" },
		"wrong base":              func(p []Run) { p[0].Base = strings.Repeat("5", 40) },
		"overlap":                 func(p []Run) { p[1].FinishedAt = p[0].FinishedAt },
		"changed team":            func(p []Run) { p[0].Team = 16 },
		"source settings":         func(p []Run) { p[0].EarlierCode = true },
		"exclusions":              func(p []Run) { p[1].Coverage.Fixtures = 1 },
		"withheld":                func(p []Run) { p[1].GitHubReport.Withheld = 1 },
		"private":                 func(p []Run) { p[1].GitHubReport = nil },
		"different PR":            func(p []Run) { p[1].GitHubReport.URL = "https://github.com/demo/shop/pull/20#issuecomment-9" },
		"unfinished report":       func(p []Run) { p[0].FinishedAt = nil; p[0].Status = "partial" },
		"failed":                  func(p []Run) { p[1].GitHubReport.Failed = true },
		"previous partial":        func(p []Run) { p[1].Status = "partial" },
		"partial now":             func(p []Run) { p[0].Coverage.Verified-- },
		"advisory":                func(p []Run) { p[0].Unresolved++ },
		"truncated":               func(p []Run) { p[0].SummaryComplete = false },
		"one line two old claims": func(p []Run) { p[1].Findings[0].Line = 8 },
		"collision after move":    func(p []Run) { p[0].Findings[2].Line = 35 },
		"ambiguous prior key":     func(p []Run) { p[1].Findings[2].AnchorKey = p[1].Findings[0].AnchorKey },
		"current duplicate":       func(p []Run) { p[0].Findings[1].Line = 7 },
		"same commit":             func(p []Run) { p[0].Head = p[1].Head },
	} {
		t.Run(name, func(t *testing.T) {
			pair := comparisonPair()
			change(pair)
			if reportLocations(pair, &pair[0], pair[0].Outcome) != nil {
				t.Error("unverified comparison")
			}
		})
	}
}
