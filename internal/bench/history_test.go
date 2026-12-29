package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func measured(t *testing.T, o Options) archive {
	t.Helper()
	a := newTestArchive(t, o)
	for _, task := range a.Plan.tasks() {
		a.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	return a
}

func freeze(t *testing.T, a archive) string {
	t.Helper()
	dir := t.TempDir()
	if err := saveJSON(testRoot(t, dir), "results.json", a); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestHistoryPairedAndOverallRates(t *testing.T) {
	o := testOptions(t)
	o.Configs = "B"
	before, after := measured(t, o), measured(t, o)
	before.Plan.Assessment = "argus-readonly/v0"
	failed, alarmed := false, false
	for _, task := range after.Plan.tasks() {
		pre, post := &before.Trials[task.key()][0], &after.Trials[task.key()][0]
		post.InputTokens, post.OutputTokens, post.Seconds = 200, 50, 1
		switch {
		case !failed && task.sample.Expected > 0:
			pre.Failure = "workers"
			pre.Workers = 6
			pre.score = score{}
			failed = true
		case !alarmed && task.sample.Expected == 0:
			pre.FalsePositives = 1
			alarmed = true
		}
	}
	if err := before.validate(); err == nil {
		t.Fatal("historical run must not be resumed under a different prompt")
	}
	old, newDir := freeze(t, before), freeze(t, after)
	oldBytes, err := os.ReadFile(filepath.Join(old, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := Compare(t.Context(), old, newDir)
	if err != nil {
		t.Fatal(err)
	}
	if !h.Compatible || !h.ControlsMatched || h.Complete || len(h.Configs) != 1 || !slices.Equal(h.Changes, []string{"assessment"}) {
		t.Fatalf("%+v", h)
	}
	c := h.Configs[0]
	ptrEquals(t, "completion", c.Delta.Completion, .25)
	ptrEquals(t, "precision", c.Delta.Precision, .5)
	ptrEquals(t, "recall", c.Delta.Recall, 0)
	ptrEquals(t, "recall floor", c.Delta.RecallFloor, .5)
	ptrEquals(t, "median", c.Delta.MedianSeconds, -1)
	ptrEquals(t, "tokens/completion", c.Delta.TokensPerCompletion, 250-2000.0/3)
	ptrEquals(t, "tokens/TP", c.Delta.TokensPerTP, -1500)
	if c.Paired.Pairs != 3 || c.Paired.Excluded != 1 || c.Paired.Wins != 1 || c.Paired.Ties != 2 || c.Paired.Losses != 0 {
		t.Fatal(c.Paired)
	}
	ptrEquals(t, "matched precision", c.Paired.DeltaPrecision, .5)
	ptrEquals(t, "matched recall", c.Paired.DeltaRecall, 0)
	ptrEquals(t, "matched mean F1", c.Paired.DeltaF1, 1.0/3)
	ptrEquals(t, "matched mean seconds", c.Paired.DeltaSeconds, -1)
	ptrEquals(t, "matched mean tokens", c.Paired.DeltaTokens, -250)
	text := h.Markdown()
	for _, want := range []string{"Incomplete studies", "Matched completed reviews", "+25.0 pp", "-250.00"} {
		if !strings.Contains(text, want) {
			t.Fatal("comparison omits", want)
		}
	}
	if strings.Contains(text, "%!") {
		t.Fatal("broken table formatting")
	}
	again, err := os.ReadFile(filepath.Join(old, "results.json"))
	if err != nil || !bytes.Equal(oldBytes, again) {
		t.Fatal("comparison modified baseline")
	}
	for _, dir := range []string{old, newDir} {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 1 || files[0].Name() != "results.json" {
			t.Fatal("comparison wrote files")
		}
	}
}

func TestHistoryFlagsConfoundingControls(t *testing.T) {
	o := testOptions(t)
	old, current := measured(t, o), measured(t, o)
	p := &old.Plan
	p.Assessment = "argus-readonly/v0"
	p.Protocol = "argus-bench/v0"
	p.Version = "v0.0.1"
	p.Model = "synthetic/previous-model"
	p.Effort = "previous"
	p.BudgetUSD += .25
	p.Timeout += time.Second
	p.Samples[0].Image = "private-registry.invalid/sandbox:prior"
	slices.Reverse(p.Samples)
	p.Corpus = digest(p.Samples)
	h, err := Compare(t.Context(), freeze(t, old), freeze(t, current))
	if err != nil {
		t.Fatal(err)
	}
	if h.ControlsMatched || !h.Compatible || !h.Complete || len(h.Configs) != 2 {
		t.Fatalf("%+v", h)
	}
	for _, want := range []string{"assessment", "protocol", "sleipnir_version", "model", "effort", "budget_usd", "timeout", "image", "order"} {
		if !slices.Contains(h.Changes, want) {
			t.Fatal("missing drift warning", want)
		}
	}
	if slices.Contains(h.Changes, "corpus") {
		t.Fatal("image or ordering changed fixture content")
	}
	b, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("private-registry")) || strings.Contains(h.Markdown(), "private-registry") {
		t.Fatal("image identity disclosed")
	}
	if !strings.Contains(h.Markdown(), "Controls changed") {
		t.Fatal("silent confounds")
	}
}

func TestHistoryIncompatibleInputsNeverProduceDeltas(t *testing.T) {
	o := testOptions(t)
	baseline := freeze(t, measured(t, o))
	for name, change := range map[string]func(*archive){
		"corpus": func(a *archive) {
			a.Plan.Samples[0].Digest = digest("changed labels")
			a.Plan.Corpus = digest(a.Plan.Samples)
		},
		"configs": func(a *archive) { alt := o; alt.Configs = "B,D"; *a = measured(t, alt) },
		"repeat":  func(a *archive) { a.Plan.Repeat++ },
	} {
		t.Run(name, func(t *testing.T) {
			a := measured(t, o)
			change(&a)
			h, err := Compare(t.Context(), baseline, freeze(t, a))
			if err != nil {
				t.Fatal(err)
			}
			if h.Compatible || len(h.Configs) != 0 || !slices.Contains(h.Changes, name) || !strings.Contains(h.Markdown(), "Incompatible studies") {
				t.Fatal("non-comparable data mixed", h)
			}
		})
	}
}

func TestHistoryOmittedUsageAndEmptyPairs(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A"
	o.Limit = 1
	a, b := measured(t, o), measured(t, o)
	key := a.Plan.tasks()[0].key()
	b.Trials[key] = append([]attempt{{StartedAt: time.Now().UTC(), Failure: "timeout"}}, b.Trials[key]...)
	h := compareHistory(a, b)
	if h.Configs[0].Delta.TokensPerTP != nil || h.Configs[0].Delta.TokensPerCompletion != nil {
		t.Fatal("invented efficiency for incomplete metering")
	}
	ptrEquals(t, "paired tokens only use successful attempts", h.Configs[0].Paired.DeltaTokens, 0)
	delete(b.Trials, key)
	h = compareHistory(a, b)
	x := h.Configs[0]
	if x.Paired.DeltaF1 != nil || x.Paired.DeltaTokens != nil || x.Paired.DeltaSeconds != nil || x.Paired.Pairs != 0 || x.Paired.Excluded != 1 {
		t.Fatal("unpaired evidence entered paired denominator")
	}
	ptrEquals(t, "completion fell", x.Delta.Completion, -1)
}

func TestHistoryRequiresIdleValidatedArchives(t *testing.T) {
	o := testOptions(t)
	a := measured(t, o)
	baseline := freeze(t, a)
	clear(a.Trials)
	a.Trials["unknown"] = []attempt{}
	if _, err := Compare(t.Context(), baseline, freeze(t, a)); err == nil {
		t.Fatal("bad archive accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compare(ctx, baseline, baseline); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
	lock, err := lockDirectory(testRoot(t, baseline))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Compare(t.Context(), baseline, baseline); err == nil {
		t.Fatal("active trial accepted")
	}
}
