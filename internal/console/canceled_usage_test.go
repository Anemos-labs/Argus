package console

import (
	"context"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

func canceledUsageFixture(t *testing.T) (*Service, Project, webhook.Job) {
	t.Helper()
	s, err := Open(t.Context(), Config{State: filepath.Join(t.TempDir(), "state"), Workers: 1, Review: review.Config{Work: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	p := feedbackProject(41, 57, "Demo/Palette")
	p.Automatic, p.Private = true, true
	s.cfg.Live, s.app, s.engine = true, &github.App{}, true
	s.db.Projects = []Project{p}
	return s, p, webhook.Job{Installation: p.Installation, RepositoryID: p.RepositoryID,
		Repo: p.Repo, Number: 9, Head: strings.Repeat("a", 40), Reason: "opened"}
}

// Hold a real queue worker across cancellation. A successful response can be
// in flight while the stop is committed, even though its results are stale.
func TestCanceledReviewSettlesFinalUsage(t *testing.T) {
	for _, stop := range []string{"admin", "closed"} {
		t.Run(stop, func(t *testing.T) {
			s, p, j := canceledUsageFixture(t)
			started, release := make(chan webhook.Job, 1), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			s.execute = func(ctx context.Context, runner *review.Runner, job webhook.Job) review.Outcome {
				runner.Progress(review.Outcome{Status: "running", Head: job.Head, InputTokens: 11, OutputTokens: 7,
					CheckDecision: &review.CheckDecision{Mode: "all", Reason: "passed"},
					Findings:      []review.Summary{{Title: "unverified"}}, SummaryComplete: true, Unresolved: 2})
				runner.Stage("review")
				runner.Cfg.Activity(harness.Activity{Events: 8, InputTokens: 9999, OutputTokens: 9999})
				started <- job
				<-release
				if ctx.Err() == nil {
					t.Error("worker did not receive cancellation")
				}
				final := review.Outcome{
					Head: job.Head, Status: "completed", Message: "late message", GateConclusion: "success",
					Posted: 2, Findings: []review.Summary{{Title: "late finding"}}, SummaryComplete: true,
					Unresolved: 4, UnresolvedHigh: 3,
					GitHubReport: &review.GitHubReport{URL: "late link"}, Teams: []review.TeamEvidence{{Focus: "late team"}},
					Workers: 12, InputTokens: 90, OutputTokens: 42, ReasoningTokens: 20, ProviderTurns: 17, Cutoffs: 3, CostUSD: .25,
				}
				final.Memory.Context = "private text"
				runner.Progress(final)
				return final
			}
			if !s.admit(j) {
				t.Fatal("could not admit synthetic review")
			}
			select {
			case j = <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("worker did not start")
			}
			if stop == "admin" {
				s.mu.Lock()
				stopped := s.stop(j.ID) && s.persist()
				s.mu.Unlock()
				if !stopped {
					t.Fatal("could not stop active job")
				}
			} else {
				s.cancelPR(j)
			}
			s.mu.Lock()
			before := *s.db.run(j.ID)
			// An unrelated catalog transaction can replace the run slice before exit.
			next := s.db.clone()
			next.project(p.ID).Enabled = false
			saved := s.commit(next)
			s.mu.Unlock()
			if !saved || before.Status != "canceled" || before.FinishedAt == nil || len(before.Findings) != 0 ||
				before.Unresolved != 0 || before.CheckDecision != nil || before.SummaryComplete || before.InputTokens != 11 {
				t.Fatal("stop did not immediately close the run and withhold unverified results")
			}
			unblock()
			s.q.Close()
			disk, err := load(s.cfg.State)
			if err != nil {
				t.Fatal(err)
			}
			want := before
			want.Workers, want.InputTokens, want.OutputTokens = 12, 90, 42
			want.ReasoningTokens, want.ProviderTurns, want.Cutoffs, want.CostUSD = 20, 17, 3, .25
			if !reflect.DeepEqual(disk.run(j.ID), &want) || !reflect.DeepEqual(s.db.run(j.ID), &want) || len(s.activity) != 0 {
				t.Fatal("late worker changed more than the seven totals or lost the final usage")
			}
			ops, _ := operationScorecards(disk.Projects, disk.Runs)
			usage := ops.All.Providers.Astra
			if ops.All.Canceled != 1 || usage.UsageSamples != 1 || *usage.InputTokens != 90 || *usage.OutputTokens != 42 ||
				usage.CostSamples != 1 || *usage.CostUSD != .25 {
				t.Fatal("canceled review usage was not counted exactly once")
			}
		})
	}
}

func TestCanceledUsageIgnoresRemovedOrStaleRuns(t *testing.T) {
	for _, name := range []string{"removed", "pruned", "replacement", "new dispatch", "other project", "renamed", "stale head", "completed", "empty", "invalid"} {
		t.Run(name, func(t *testing.T) {
			s, p, j := canceledUsageFixture(t)
			j.ID = "dispatch"
			s.db.Runs = []Run{{ID: j.ID, ProjectID: p.ID, Repo: j.Repo, Number: j.Number, Reason: j.Reason,
				Outcome: review.Outcome{Status: "queued", Head: j.Head}}}
			var before catalog
			s.execute = func(_ context.Context, _ *review.Runner, _ webhook.Job) review.Outcome {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.db.finish(j.ID, "canceled", "Stopped.")
				r := s.db.run(j.ID)
				r.InputTokens = 11
				result := review.Outcome{Status: "completed", Head: j.Head, InputTokens: 22, OutputTokens: 9}
				switch name {
				case "removed":
					s.db.Projects, s.db.Runs, s.db.AutomaticUsage = nil, nil, nil
				case "pruned":
					s.db.Runs = nil
				case "replacement":
					r.StartedAt, r.FinishedAt, r.Status = nil, nil, "queued"
				case "new dispatch":
					start := *r.StartedAt
					r.StartedAt = &start
				case "other project":
					r.ProjectID = "99-43"
				case "renamed":
					s.db.project(p.ID).Repo = "Demo/Renamed"
				case "stale head":
					result.Head = strings.Repeat("b", 40)
				case "completed":
					r.Status = "completed"
				case "empty":
					result = review.Outcome{}
				case "invalid":
					result.CostUSD = math.NaN()
				}
				before = s.db.clone()
				return result
			}
			s.work(t.Context(), j)
			if before.Version == 0 || !reflect.DeepEqual(before, s.db) || len(s.activity) != 0 {
				t.Fatal("stale worker changed catalog state")
			}
		})
	}
}
