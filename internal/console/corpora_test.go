package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/review"
)

// All synthetic directories live under a temporary root. The public
// constructor sees an ordinary custom path. Only this test substitutes a
// temporary directory for the installation root, with no external worker.
func packagedEvaluator(t *testing.T) (*Evaluator, <-chan bench.Options) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	fixtures := filepath.Join(root, "fixtures")
	writeEvaluationPair(t, fixtures, "dev", "")
	for name, pairs := range map[string]int{"challenge": 6, "selfreview": 6, "constraints": 4, "continuity": 8, "ledger": 8} {
		for pair := range pairs {
			writeEvaluationPair(t, filepath.Join(root, name), "holdout", fmt.Sprintf("%s%d-", name, pair))
		}
	}
	cfg := review.Config{Work: t.TempDir(), FileOnly: true}
	e := NewEvaluator(t.TempDir(), fixtures, cfg, true)
	t.Cleanup(e.Close)
	called := make(chan bench.Options, 1)
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		runtime := bench.FileOnlyRuntime
		if o.Restricted {
			runtime = bench.EvidenceOnlyRuntime
		}
		_, running, msg, _ := e.Status()
		if !running || !strings.Contains(msg, filepath.Base(o.Corpus)+" ("+runtime+")") ||
			strings.Contains(msg, root) {
			t.Error("active status omitted the selected corpus or runtime, or exposed a local path")
		}
		select {
		case called <- o:
			return bench.Summary{}, errors.New("synthetic stop before model execution")
		case <-ctx.Done():
			return bench.Summary{}, ctx.Err()
		}
	}
	if !slices.Equal(e.snapshot().corpora(), []string{"fixtures"}) || e.StartMatrix("A", "holdout", 2, "challenge", false) != ErrEvaluationDisabled {
		t.Fatal("a custom directory exposed its siblings")
	}
	e.bundles = evaluationBundles(fixtures, root)
	if !slices.Equal(e.snapshot().corpora(), []string{"fixtures", "challenge", "selfreview", "constraints", "continuity", "ledger"}) {
		t.Fatal("missing packaged holdouts")
	}
	return e, called
}

func selectedOptions(t *testing.T, e *Evaluator, called <-chan bench.Options) bench.Options {
	t.Helper()
	evaluationDone(t, e)
	select {
	case opts := <-called:
		return opts
	default:
		t.Fatal("valid matrix did not reach the synthetic runner")
		return bench.Options{}
	}
}

func TestEvaluationMatrixSelection(t *testing.T) {
	e, called := packagedEvaluator(t)
	ids := e.snapshot().corpora()
	ids[0] = "other"
	if e.snapshot().corpora()[0] != "fixtures" {
		t.Fatal("returned corpus IDs are shared mutable state")
	}
	for id, total := range map[string]int{"challenge": 12, "selfreview": 12, "constraints": 8, "ledger": 16} {
		for _, restricted := range []bool{false, true} {
			runtime := bench.FileOnlyRuntime
			if restricted {
				runtime = bench.EvidenceOnlyRuntime
			}
			for limit := 0; limit <= total; limit += 2 {
				if err := e.StartMatrix("B, E", "holdout", limit, id, restricted); err != nil {
					t.Fatal(err)
				}
				o := selectedOptions(t, e, called)
				if !o.Live || o.Restricted != restricted || !o.FileOnly || o.Image != "" || o.Configs != "B,E" || o.Split != "holdout" ||
					o.Corpus != filepath.Join(filepath.Dir(e.defaults.Corpus), id) || o.Limit != limit {
					t.Fatal("selected matrix lost its corpus, runtime or options")
				}
				expected := limit
				if expected == 0 {
					expected = total
				}
				s, err := bench.Preview(o)
				if err != nil || s.Planned != 2*expected || s.Runtime != runtime {
					t.Fatal("wrong plan size or runtime for the selected holdout")
				}
			}
		}
	}
	for _, id := range []string{"", "fixtures"} {
		if err := e.StartMatrix("A,B,C", "dev", 0, id, false); err != nil {
			t.Fatal(err)
		}
		if got := selectedOptions(t, e, called); got != e.defaults {
			t.Fatal("a holdout or evidence-only selection persisted in defaults")
		}
	}
	e.Close()
	if ids := e.snapshot().corpora(); ids == nil || len(ids) != 0 || e.StartMatrix("B", "holdout", 0, "challenge", false) != ErrEvaluationDisabled {
		t.Fatal("closed evaluator advertised a runnable corpus")
	}
	offline := NewEvaluator(t.TempDir(), e.defaults.Corpus, review.Config{}, false)
	defer offline.Close()
	if ids := offline.snapshot().corpora(); ids == nil || len(ids) != 0 {
		t.Fatal("offline deployment advertised runnable corpora")
	}
}

func TestEvaluationMatrixInvalidChoices(t *testing.T) {
	e, _ := packagedEvaluator(t)
	for _, id := range []string{"../fixtures", e.defaults.Corpus, "./challenge", "challenge/", "CHALLENGE", " selfreview", "unknown", "fixtures\x00"} {
		if err := e.StartMatrix("A", "holdout", 2, id, false); err != ErrEvaluationOptions {
			t.Fatal("unrecognized browser input reached the filesystem")
		}
	}
	for id, total := range map[string]int{"challenge": 12, "selfreview": 12, "constraints": 8, "continuity": 16, "ledger": 16} {
		for _, split := range []string{"dev", "all", " holdout", ""} {
			if err := e.StartMatrix("D", split, 2, id, false); err != ErrEvaluationOptions {
				t.Fatal("a holdout selection accepted an unsupported split")
			}
		}
		for _, limit := range []int{-2, 1, 3, total - 1, total + 2} {
			if err := e.StartMatrix("D", "holdout", limit, id, false); err != ErrEvaluationOptions {
				t.Fatal("a holdout selection accepted an unsupported case count")
			}
		}
	}
	for _, limit := range []int{10, 12} {
		if err := e.StartMatrix("A", "holdout", limit, "constraints", true); err != ErrEvaluationOptions {
			t.Fatal("constraints exceeded its eight-case limit")
		}
	}
	docker := evaluationFixture(t)
	if err := docker.StartMatrix("A", "dev", 2, "fixtures", true); err != ErrEvaluationOptions {
		t.Fatal("evidence-only selection reached a Docker runtime")
	}
}

func TestEvaluationMatrixIdentityAndRotation(t *testing.T) {
	e, called := packagedEvaluator(t)
	original := savePreview(t, e.defaults.Out, e.defaults)
	if err := e.StartMatrix("A,B,C", "holdout", 2, "challenge", false); err != nil {
		t.Fatal(err)
	}
	o := selectedOptions(t, e, called)
	normal := savePreview(t, o.Out, o)
	if normal.Corpus == original.Corpus || normal.PlanID == original.PlanID || normal.Runtime != bench.FileOnlyRuntime || o.RetryFailed {
		t.Fatal("holdout reused a fixture plan")
	}
	if err := e.StartMatrix("A,B,C", "holdout", 2, "challenge", true); err != nil {
		t.Fatal(err)
	}
	o = selectedOptions(t, e, called)
	restricted := savePreview(t, o.Out, o)
	if restricted.Corpus != normal.Corpus || restricted.PlanID == normal.PlanID || restricted.Runtime != bench.EvidenceOnlyRuntime || o.RetryFailed {
		t.Fatal("restricted plan reused an ordinary plan or changed the selected cases")
	}
	if err := e.Start("A,B,C", "dev", 0); err != nil {
		t.Fatal(err)
	}
	o = selectedOptions(t, e, called)
	if got, err := bench.Preview(o); err != nil || got.PlanID != original.PlanID || o.RetryFailed {
		t.Fatal("legacy selection changed its plan identity")
	}
	list, _, err := e.history(t.Context(), "")
	if err != nil || len(list.Items) != 3 {
		t.Fatal("rotation lost a report")
	}
	for _, s := range []bench.Summary{original, normal, restricted} {
		if !slices.ContainsFunc(list.Items, func(item historyItem) bool {
			return item.PlanID == s.PlanID && item.Corpus == s.Corpus && item.Runtime == s.Runtime && item.Retained
		}) {
			t.Fatal("archived plan lost its runtime or corpus identity")
		}
	}
	if _, _, msg, _ := e.Status(); strings.Contains(msg, filepath.Dir(o.Corpus)) {
		t.Fatal("evaluation status exposed a filesystem path")
	}
}

func TestEvaluationBundleSafety(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	fixtures := filepath.Join(root, "fixtures")
	writeEvaluationPair(t, fixtures, "dev", "")
	challenge := filepath.Join(root, "challenge")
	other := filepath.Join(root, "other")
	writeEvaluationPair(t, other, "holdout", "")
	// The on-disk target is a valid plan. Its alias is not an installed bundle.
	if err := os.Symlink(other, challenge); err != nil {
		t.Skip("symlinks unavailable")
	}
	writeEvaluationPair(t, filepath.Join(root, "selfreview"), "dev", "")
	if len(evaluationBundles(fixtures, root)) != 0 {
		t.Fatal("unsafe link or missing holdout accepted")
	}
	if err := os.Remove(challenge); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, challenge); err != nil {
		t.Fatal(err)
	}
	if len(evaluationBundles(fixtures+"/.", root)) != 0 || len(evaluationBundles(fixtures, root)) != 1 {
		t.Fatal("only an exact packaged path should enable the holdout")
	}
	for _, mode := range []os.FileMode{0o002, 0o100, 0o777, 0o770} {
		if err := os.Chmod(challenge, mode); err != nil {
			t.Fatal(err)
		}
		if len(evaluationBundles(fixtures, root)) != 0 {
			t.Fatal("inaccessible or mutable packaged directory exposed")
		}
	}
	if err := os.Chmod(challenge, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(challenge, "short", "case.json"), []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(evaluationBundles(fixtures, root)) != 0 {
		t.Fatal("malformed holdout exposed")
	}
}

func TestEvaluationBundleReplaced(t *testing.T) {
	e, _ := packagedEvaluator(t)
	root := filepath.Dir(e.defaults.Corpus)
	old := filepath.Join(root, "challenge")
	if err := os.Rename(old, filepath.Join(root, "previous")); err != nil {
		t.Fatal(err)
	}
	writeEvaluationPair(t, old, "holdout", "")
	if err := e.StartMatrix("A", "holdout", 2, "challenge", false); err != ErrEvaluationDisabled {
		t.Fatal("a replacement directory ran under a prior selection")
	}
	if got := e.snapshot().corpora(); !slices.Equal(got, []string{"fixtures", "selfreview", "constraints", "continuity", "ledger"}) {
		t.Fatal("missing or changed packages affected unrelated choices")
	}
}

func TestEvaluationMatrixAdminAPI(t *testing.T) {
	f := newGitHubConsole(t)
	e, called := packagedEvaluator(t)
	f.s.eval.Close()
	f.s.eval = e
	f.s.cfg.Review.FileOnly = true
	var state struct {
		System struct {
			Corpora   []string
			Benchmark bool
		}
	}
	raw := f.call("/api/state", nil, 200)
	if err := json.Unmarshal(raw, &state); err != nil || !state.System.Benchmark ||
		!slices.Equal(state.System.Corpora, []string{"fixtures", "challenge", "selfreview", "constraints", "continuity", "ledger"}) ||
		strings.Contains(string(raw), filepath.Dir(e.defaults.Corpus)) {
		t.Fatal("dashboard omitted available corpus IDs or exposed the installation path")
	}
	const path = "/api/evaluations/run"
	req := map[string]any{"configs": "B,E", "split": "holdout", "limit": 10, "corpus": "selfreview", "restricted": true}
	cookie := f.cookie
	f.cookie = nil
	f.call(path, req, 401)
	f.cookie = cookie
	f.call(path, f.previewEvaluation(req), 200)
	if opts := selectedOptions(t, e, called); opts.Corpus != filepath.Join(filepath.Dir(e.defaults.Corpus), "selfreview") ||
		!opts.Restricted || opts.Limit != 10 || opts.Configs != "B,E" || opts.Split != "holdout" {
		t.Fatal("admin API dropped matrix selection fields")
	}
	req["corpus"] = "constraints"
	f.call(path, req, 400)
	req["limit"] = 8
	req["restricted"] = "false"
	f.call(path, req, 400)
	for _, restricted := range []bool{false, true} {
		req["restricted"] = restricted
		f.call(path, f.previewEvaluation(req), 200)
		if opts := selectedOptions(t, e, called); opts.Restricted != restricted || opts.Limit != 8 || filepath.Base(opts.Corpus) != "constraints" {
			t.Fatal("constraints launch lost the selected case count or evidence mode")
		}
	}
	req["corpus"] = "continuity"
	f.call(path, req, 400)
	req["limit"] = 0
	f.call(path, f.previewEvaluation(req), 200)
	if opts := selectedOptions(t, e, called); !opts.Restricted || opts.Split != "holdout" || opts.Limit != 0 || filepath.Base(opts.Corpus) != "continuity" {
		t.Fatal("continuity request did not use a complete holdout")
	}
	req["corpus"] = "ledger"
	req["limit"] = 15
	f.call(path, req, 400)
	req["limit"] = 14
	f.call(path, f.previewEvaluation(req), 200)
	if opts := selectedOptions(t, e, called); !opts.Restricted || opts.Split != "holdout" || opts.Limit != 14 || filepath.Base(opts.Corpus) != "ledger" {
		t.Fatal("ledger request lost the selected pair count or evidence mode")
	}
	req["limit"] = 0
	req["corpus"] = e.defaults.Corpus
	if raw := f.call(path, req, 400); strings.Contains(string(raw), e.defaults.Corpus) {
		t.Fatal("invalid selection disclosed a path")
	}
	f.call(path, f.previewEvaluation(map[string]any{"configs": "A,B,C", "split": "dev", "limit": 0}), 200)
	want := e.defaults
	want.ExpectedPlanID = historyPreview(t, want).PlanID
	if opts := selectedOptions(t, e, called); opts != want {
		t.Fatal("default selection changed its planned matrix")
	}
}

func TestContinuityUsesCompleteHoldout(t *testing.T) {
	e, called := packagedEvaluator(t)
	for _, restricted := range []bool{false, true} {
		for limit := 1; limit <= 18; limit++ {
			if err := e.StartMatrix("A", "holdout", limit, "continuity", restricted); err != ErrEvaluationOptions {
				t.Fatalf("continuity accepted explicit limit %d", limit)
			}
		}
		if err := e.StartMatrix("A,B,C,D,E", "holdout", 0, "continuity", restricted); err != nil {
			t.Fatal(err)
		}
		o := selectedOptions(t, e, called)
		s, err := bench.Preview(o)
		if err != nil || s.Planned != 80 || s.Completed != 0 || s.Failed != 0 || o.Restricted != restricted ||
			o.Limit != 0 || o.Cases != "" || o.Suite != "" || o.Split != "holdout" || filepath.Base(o.Corpus) != "continuity" {
			t.Fatal("incomplete or filtered continuity matrix")
		}
	}
}

func TestContinuityUnavailableWithIncompletePackage(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	fixtures := filepath.Join(root, "fixtures")
	writeEvaluationPair(t, fixtures, "dev", "")
	for pair := range 9 {
		writeEvaluationPair(t, filepath.Join(root, "continuity"), "holdout", fmt.Sprintf("pair%d-", pair))
		bundles := evaluationBundles(fixtures, root)
		if (len(bundles) == 1) != (pair == 7) {
			t.Fatal("only a complete 16-case continuity package may be offered")
		}
	}
}

// Check only aggregate dry plans. The console and its tests never need
// individual holdout identifiers, labels or source code.
func TestFrozenContinuityDryPlan(t *testing.T) {
	for _, mode := range []string{"", bench.FileOnlyRuntime, bench.EvidenceOnlyRuntime} {
		o := bench.Defaults()
		o.Corpus, o.Split, o.Configs = "../../benchmarks/continuity", "holdout", "A,B,C,D,E"
		o.FileOnly, o.Restricted = mode != "", mode == bench.EvidenceOnlyRuntime
		plan, err := bench.Preview(o)
		if err != nil || plan.Runtime != mode || plan.Planned != 80 || plan.Completed != 0 || plan.Failed != 0 {
			t.Fatal("the full continuity dry plan must schedule 80 trials without starting any workers")
		}
	}
}

func TestFrozenLedgerDryPlan(t *testing.T) {
	for _, mode := range []string{"", bench.FileOnlyRuntime, bench.EvidenceOnlyRuntime} {
		o := bench.Defaults()
		o.Corpus, o.Split, o.Configs = "../../benchmarks/ledger", "holdout", "A,B,C,D,E,F,G,H"
		o.FileOnly, o.Restricted = mode != "", mode == bench.EvidenceOnlyRuntime
		for limit := 0; limit <= 16; limit += 2 {
			o.Limit = limit
			cases := limit
			if cases == 0 {
				cases = 16
			}
			plan, err := bench.Preview(o)
			if err != nil || plan.Runtime != mode || plan.Planned != 8*cases || len(plan.Configs) != 8 ||
				plan.Completed != 0 || plan.Failed != 0 {
				t.Fatalf("unexpected ledger dry plan for %q with limit %d: %v", mode, limit, err)
			}
			for _, m := range plan.Configs {
				if m.Planned != cases || m.Attempts != 0 || m.PlannedLabels < cases/2 ||
					m.PlannedLabels > cases || cases == 16 && m.PlannedLabels != 11 {
					t.Fatalf("unexpected ledger plan totals for %s with limit %d", m.ID, limit)
				}
			}
		}
	}
}
