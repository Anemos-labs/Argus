package console

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func TestStageTimesAccumulateVisitsWithoutRoundingDrift(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().UTC()
		a := newRunActivity(t.Context(), review.Config{Team: 128, Timeout: time.Hour}, true, start)
		for i, stage := range []string{"fetch", "map", "inventory", "search", "review", "synthesis", "review", "review", "verify", "publish", "finalize"} {
			time.Sleep(600 * time.Microsecond)
			a.stage(stage)
			v := a.snapshot()
			if !validStageTimes(v.StageTimes, &start, &v.Since) || v.Stage != stage || v.Since.UnixMilli()-start.UnixMilli() != int64((i+1)*6/10) {
				t.Fatalf("invalid boundaries at %s: %+v", stage, v.StageTimes)
			}
		}
		last := a.snapshot()
		// The three visits cover [3,3), [4,4) and [4,5) in whole ms.
		if got := last.StageTimes[5]; got.Stage != "review" || got.Visits != 3 || got.MS != 1 || len(last.StageTimes) != 10 {
			t.Fatal(last.StageTimes)
		}
		last.StageTimes[0].MS = 1000
		time.Sleep(time.Second)
		a.stage("finalize")
		a.stage("unknown")
		actual := a.snapshot()
		if actual.Since != last.Since || actual.StageTimes[0].MS != 0 {
			t.Fatal("snapshot mutated or duplicate stage reset its clock")
		}
	})
}

func TestClockReversalDropsOnlyTheTimingBreakdown(t *testing.T) {
	a := newRunActivity(t.Context(), review.Config{}, false, time.Now().UTC().Add(time.Minute))
	a.stage("fetch")
	a.stage("map")
	v := a.snapshot()
	if v.Stage != "map" || v.StageTimes != nil {
		t.Fatal("timeline reconstructed after clock reversal")
	}
}

func TestTimingCatalogReadsEarlierRunsAndRejectsInconsistentMeasurements(t *testing.T) {
	p := feedbackProject(11, 12, "org/project")
	old := feedbackReview(p, "untimed")
	start := old.FinishedAt.Add(-10 * time.Second)
	old.StartedAt = &start
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil || fields["stageTimes"] != nil {
		t.Fatal("untimed review changed shape")
	}
	timed := old
	timed.ID = "timed"
	timed.StageTimes = []stageTime{{"access", 200, 1}, {"fetch", 1800, 1}, {"review", 8000, 2}}
	split := old
	split.ID = "split"
	split.StageTimes = []stageTime{{"access", 200, 1}, {"github", 1100, 1}, {"checkout", 700, 1}, {"review", 8000, 2}}
	db := catalog{Version: 1, Projects: []Project{p}, Runs: []Run{old, timed, split}}
	for i, rows := range [][]stageTime{
		{{"access", 10000, 1}, {"access", 0, 1}}, {{"access", 1, 1}, {"unknown", 9999, 1}}, {{"fetch", 10000, 1}},
		{{"access", 10000, 0}}, {{"access", 9999, 1}}, {{"access", 10001, 1}},
		{{"access", -10, 1}, {"fetch", 10010, 1}}, {{"access", 10000, 1_000_001}},
	} {
		r := old
		r.ID = string(rune('a' + i))
		r.StageTimes = rows
		db.Runs = append(db.Runs, r)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := db.save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := load(dir)
	if err != nil || len(got.Runs) != len(db.Runs) {
		t.Fatal("verdict lost", err)
	}
	for _, r := range got.Runs {
		if r.GateConclusion != old.GateConclusion {
			t.Fatal("timing data changed verdict")
		}
		switch r.ID {
		case split.ID:
			if !slices.Equal(r.StageTimes, split.StageTimes) {
				t.Fatal("lost separate GitHub and Git timings")
			}
		case timed.ID:
			if !slices.Equal(r.StageTimes, timed.StageTimes) {
				t.Fatal("lost timings")
			}
		default:
			if r.StageTimes != nil {
				t.Error("incomplete times present", r.ID)
			}
		}
	}
}

func TestCompletedTimesIncludeLastVisitAndIgnoreLateEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().UTC()
		a := newRunActivity(t.Context(), review.Config{Team: 8}, true, start)
		time.Sleep(time.Second)
		a.stage("review")
		time.Sleep(3 * time.Second)
		a.stage("synthesis")
		time.Sleep(1200 * time.Millisecond)
		a.stage("review")
		clock := time.Now().UTC()
		time.Sleep(4 * time.Second)
		end := time.Now().UTC()
		for _, bad := range []struct {
			start *time.Time
			end   time.Time
		}{
			{nil, end}, {&start, clock.Add(-time.Nanosecond)}, {&clock, end}, {&end, end},
		} {
			if a.completedTimes(bad.start, bad.end) != nil {
				t.Fatal("accepted an inconsistent clock")
			}
		}
		want := []stageTime{{"access", 1000, 1}, {"review", 7000, 2}, {"synthesis", 1200, 1}}
		got := a.completedTimes(&start, end)
		if !slices.Equal(got, want) || a.snapshot().StageTimes[1].MS != 3000 {
			t.Fatalf("closing a stage changed live measurements or lost time: %+v", got)
		}
		time.Sleep(2 * time.Second)
		a.stage("verify")
		if !slices.Equal(got, want) || a.completedTimes(&start, end) != nil {
			t.Fatal("late event changed saved times or extended the run")
		}
	})
}
