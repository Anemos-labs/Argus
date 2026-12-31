package harness

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestPlanBatchesChecksWireAndExpandedSizes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	tasks := []string{"one &", "two <", "three >", "four !", "five ☀", "six Δ", "seven α", "eight π"}
	cfg := batchTestConfig(len(tasks))
	cfg.Slots = 2
	size := func(sub []string) int {
		b, err := json.Marshal(map[string][]string{"tasks": sub})
		if err != nil {
			t.Fatal(err)
		}
		return len(b)
	}
	single, err := batchGoal(ctx, tasks, maxBatchInput, maxBatchJSON)
	if err != nil {
		t.Fatal(err)
	}
	full := len(single) + len("8\n")
	for _, tc := range []struct {
		wire, expanded int
		split          bool
	}{
		{full, size(tasks), false}, {full - 1, size(tasks), true}, {full, size(tasks) - 1, true},
		{full, max(size(tasks[0:2]), size(tasks[2:4]), size(tasks[4:6]), size(tasks[6:8])), true},
	} {
		parts, err := planBatches(ctx, cfg, tasks, tc.wire, tc.expanded)
		if err != nil || (len(parts) > 1) != tc.split {
			t.Fatalf("bad plan %+v: %d %v", tc, len(parts), err)
		}
		next := 0
		for _, p := range parts {
			sub := tasks[next : next+p.count]
			next += p.count
			want, err := batchGoal(ctx, sub, maxBatchInput, maxBatchJSON)
			if p.count > cfg.Slots {
				want = batchPrefix + strconv.Itoa(p.count) + "\n" + strings.TrimPrefix(want, batchPrefix)
			}
			if err != nil || p.envelope != want || len(p.envelope) > tc.wire || size(sub) > tc.expanded {
				t.Fatal("wrong task order, queue header or size")
			}
		}
		if next != len(tasks) {
			t.Fatal("lost assignments")
		}
	}
	for _, last := range []string{strings.Repeat("a", 128<<10+1), "\x00", " ", strings.Repeat("<", 31)} {
		broken := slices.Clone(tasks)
		broken[len(tasks)-1] = last
		if parts, err := planBatches(ctx, cfg, broken, maxBatchInput, size(tasks[:3])); len(parts) > 0 || !errors.Is(err, errBatchInput) {
			t.Fatal("returned a partial plan with an invalid or oversized single task")
		}
	}
}

func TestSplitBatchKeepsSlotsBudgetAndRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	tasks := []string{"a", "b", "c", "d", "e", "f"}
	cfg := batchTestConfig(6)
	cfg.Slots = 2
	var updates []Activity
	cfg.Progress = func(a Activity) { updates = append(updates, a) }
	attempts := 0
	out, stats, err := runBatchAttempts(ctx, cfg, tasks, func(c Config, pending []string) ([]string, Stats, error) {
		attempts++
		if attempts == 2 {
			if !slices.Equal(pending, []string{"a", "b", "c"}) || c.Budget != .75 {
				t.Fatal("shifted or double-billed missing slots")
			}
			c.Progress(Activity{Workers: 3, Expected: 3, Started: 3, Done: true})
			return []string{"A", "B", "C"}, Stats{Workers: 3, ProviderTurns: 3, CostUSD: .125}, nil
		}
		parts := []batchPart{{3, "first"}, {3, "last"}}
		return sendBatches(ctx, c, parts, func(child Config, request string) ([]string, Stats, error) {
			if child.Team != 3 || child.slotCount() != 2 {
				t.Fatal("changed concurrency")
			}
			if request == "first" {
				if child.Budget != .5 {
					t.Fatal("did not allocate by assignment count")
				}
				child.Progress(Activity{Started: 3, Events: 4, InputTokens: 12})
				return nil, Stats{Error: true, Cutoffs: 3, ProviderTurns: 3, CostUSD: .125, InputTokens: 12}, ErrBatchCutoff
			}
			if request != "last" || child.Budget != .875 {
				t.Fatal("did not carry remaining funds")
			}
			child.Progress(Activity{Started: 3, Workers: 3, Events: 7, InputTokens: 16, Done: true})
			return []string{"D", "E", "F"}, Stats{Workers: 3, ProviderTurns: 3, InputTokens: 16, CostUSD: .125}, nil
		})
	})
	if err != nil || strings.Join(out, "") != "ABCDEF" || attempts != 2 || stats.Workers != 6 || stats.ProviderTurns != 9 || stats.Cutoffs != 3 || stats.CostUSD != .375 || stats.Error {
		t.Fatal("lost answers or usage", stats, err)
	}
	if len(updates) != 3 || updates[1].Events != 11 || updates[1].Expected != 6 || updates[1].Started != 6 || updates[1].InputTokens != 28 || updates[1].Done || !updates[2].Done || updates[2].Retrying != 3 || updates[2].Workers != 6 {
		t.Fatalf("inconsistent progress %+v", updates)
	}
}

func TestSplitBatchStopsOnFailure(t *testing.T) {
	t.Parallel()
	parts := []batchPart{{1, "first"}, {1, "second"}}
	cfg := batchTestConfig(2)
	for _, tc := range []struct {
		usage Stats
		err   error
	}{
		{Stats{Workers: 1}, errBatchLedger},
		{Stats{Workers: 1, Plan: true}, nil},
		{Stats{Workers: 1, CostUSD: .51}, nil},
		{Stats{Workers: 1, CostUSD: math.NaN()}, nil},
		{Stats{Workers: 0}, nil},
		{Stats{Cutoffs: 1}, ErrBatchCutoff},
	} {
		calls := 0
		got, _, err := sendBatches(t.Context(), cfg, parts, func(Config, string) ([]string, Stats, error) { calls++; return []string{"first"}, tc.usage, tc.err })
		if calls != 1 || got != nil || err == nil {
			t.Fatal("continued on invalid usage or ledger")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	_, stats, err := sendBatches(ctx, cfg, parts, func(Config, string) ([]string, Stats, error) {
		calls++
		cancel()
		return []string{"a"}, Stats{Workers: 1, CostUSD: .25}, nil
	})
	if !errors.Is(err, context.Canceled) || stats.CostUSD != .25 || calls != 1 {
		t.Fatal("ignored cancellation or lost spending")
	}
	got, stats, err := sendBatches(t.Context(), cfg, parts, func(Config, string) ([]string, Stats, error) {
		return nil, Stats{Error: true, Cutoffs: 1, ProviderTurns: 1, CostUSD: .125}, ErrBatchCutoff
	})
	if !errors.Is(err, ErrBatchCutoff) || got != nil || stats.Workers != 0 || stats.ProviderTurns != 2 || stats.Cutoffs != 2 || stats.CostUSD != .25 {
		t.Fatal("lost aggregate cutoff")
	}
}
