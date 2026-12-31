package console

import (
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
	"testing"
	"time"
)

func TestDiscussionDefaultMigrationOnce(t *testing.T) {
	db := catalog{Projects: []Project{{PolicyRevision: "old"}, {Policy: Policy{DiscussionContext: true}, PolicyRevision: "selected"}}}
	db.enableDiscussionDefaults()
	if !db.Projects[0].DiscussionContext || !db.Projects[0].MergedDiscussions || db.Projects[0].PolicyRevision == "old" || db.Projects[1].MergedDiscussions || db.Projects[1].PolicyRevision != "selected" {
		t.Fatal("incorrect defaults")
	}
	db.Projects[0].DiscussionContext, db.Projects[0].MergedDiscussions = false, false
	db.enableDiscussionDefaults()
	if db.Projects[0].DiscussionContext {
		t.Fatal("overrode opt-out")
	}
}

func TestCheckRefreshUsesLatestOnly(t *testing.T) {
	now := time.Now()
	run := Run{ID: "id", Number: 1, ProjectID: "p", Repo: "org/project", StartedAt: &now, FinishedAt: &now, Outcome: review.Outcome{Head: "head", Status: "partial", GateConclusion: "failure", CheckDecision: &review.CheckDecision{Mode: "all", Reason: github.CheckFinding}, DiscussionGate: &review.DiscussionGate{}}}
	s := Service{cfg: Config{Live: true}, app: &github.App{}, db: catalog{Projects: []Project{{ID: "p", Repo: run.Repo, Policy: Policy{Enabled: true, Gate: "all"}}}, Runs: []Run{run}}}
	first := s.checkTargets()
	if len(first) != 1 {
		t.Fatal("missed partial check")
	}
	s.db.Runs = []Run{{Number: 1, ProjectID: "p"}, run}
	if s.currentCheck(first[0]) {
		t.Fatal("superseded by queued job")
	}
	s.db.Runs[0].Number = 2
	s.db.Runs[0].Head = "head"
	if s.currentCheck(first[0]) {
		t.Fatal("shared SHA")
	}
	s.db.Runs = []Run{run}
	s.db.Projects[0].PolicyRevision = "other"
	if s.currentCheck(first[0]) {
		t.Fatal("project changed")
	}
}
