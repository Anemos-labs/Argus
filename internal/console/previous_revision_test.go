package console

import (
	"reflect"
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
