package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Construct a matched development pair without reading any external corpus.
// Neither the work directory nor the pretend executable exists.
func dispatchOptions(t *testing.T) Options {
	t.Helper()
	dir := t.TempDir()
	o := Defaults()
	o.Live, o.RetryFailed, o.Configs, o.MaxNewTrials = true, true, "E,F,G,H", 2
	o.Corpus, o.Out = filepath.Join(dir, "corpus"), filepath.Join(dir, "out")
	o.Binary, o.Work = filepath.Join(dir, "no-executable"), filepath.Join(dir, "work")
	o.ChatGPTFile = filepath.Join(dir, "no-credentials")
	for i, id := range []string{"first", "second"} {
		c := fixture{ID: id, Pair: "same", Title: "Sample", Suite: "correctness", Split: "dev", Language: "python", Expected: []expectation{}}
		if i == 0 {
			c.Expected = []expectation{{Path: "n.py", Start: 1, End: 1, Category: "value", Description: "Check value", Pattern: "value"}}
		}
		body, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string][]byte{
			"case.json": body,
			"base/n.py": []byte("value = 1\n"),
			"head/n.py": []byte("value = " + []string{"0", "2"}[i] + "\n"),
		}
		for name, data := range files {
			path := filepath.Join(o.Corpus, id, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return o
}

func checkDispatch(t *testing.T, o Options, want DispatchPreview) {
	t.Helper()
	got, err := PreviewDispatch(o)
	if err != nil || got != want {
		t.Fatalf("got %+v, want %+v, err %v", got, want, err)
	}
}

func rejectDispatch(t *testing.T, o Options) {
	t.Helper()
	p, err := PreviewDispatch(o)
	if err == nil || p != (DispatchPreview{}) || strings.Contains(err.Error(), filepath.Dir(o.Out)) ||
		strings.Contains(err.Error(), o.Corpus) || strings.Contains(err.Error(), "private-marker") {
		t.Fatal("unsafe preview or error")
	}
}

func dispatchArchive(t *testing.T, o Options) (archive, *os.Root) {
	t.Helper()
	p, _, err := o.prepareMatrix()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(o.Out, 0700); err != nil {
		t.Fatal(err)
	}
	return archive{Plan: p, Trials: map[string][]attempt{}}, testRoot(t, o.Out)
}

func TestPreviewDispatchFreshAndLocked(t *testing.T) {
	o := dispatchOptions(t)
	id, err := PlanID(o)
	if err != nil {
		t.Fatal(err)
	}
	want := DispatchPreview{PlanID: id, Planned: 8, Unattempted: 8, Eligible: 8, Selected: 2}
	checkDispatch(t, o, want)
	for _, absent := range []string{o.Out, o.Work, o.ChatGPTFile} {
		if _, err := os.Lstat(absent); !os.IsNotExist(err) {
			t.Fatal("preview created files")
		}
	}
	_, root := dispatchArchive(t, o)
	lock, err := lockDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	rejectDispatch(t, o)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	checkDispatch(t, o, want)
	if entries, err := os.ReadDir(o.Out); err != nil || len(entries) != 0 {
		t.Fatal("preview changed the empty output directory")
	}
	o.Live, o.RetryFailed, o.MaxNewTrials = false, false, 0
	want.Selected = 8
	checkDispatch(t, o, want)
}

func TestPreviewDispatchPendingPrefix(t *testing.T) {
	o := dispatchOptions(t)
	a, root := dispatchArchive(t, o)
	j := a.Plan.tasks()
	failed := cadenceFailure(j[2])
	a.Trials[j[0].key()] = []attempt{goodAttempt(j[0])}
	a.Trials[j[1].key()] = []attempt{cadenceFailure(j[1]), goodAttempt(j[1])}
	a.Trials[j[2].key()] = []attempt{failed, failed, failed}
	a.Trials[j[3].key()] = []attempt{{Failure: "interrupted", StartedAt: time.Unix(1, 0).UTC()}}
	a.Trials[j[5].key()] = []attempt{cadenceFailure(j[5]), cadenceFailure(j[5])}
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	id := digest(a.Plan)
	want := DispatchPreview{
		PlanID: id, CheckpointID: digest(a), CheckpointPlanID: id, Planned: 8, Completed: 2, Retryable: 2,
		Exhausted: 1, Unattempted: 3, Eligible: 5, Selected: 2, SelectedRetries: 1,
	}
	checkDispatch(t, o, want)
	o.MaxNewTrials, want.Selected, want.SelectedRetries = 3, 3, 2
	checkDispatch(t, o, want)
	o.MaxNewTrials, want.Selected = 0, 5
	checkDispatch(t, o, want)
	o.RetryFailed, want.Eligible, want.Selected, want.SelectedRetries = false, 3, 3, 0
	checkDispatch(t, o, want)
	before, err := root.ReadFile("results.json")
	if err != nil {
		t.Fatal(err)
	}
	// Reformatting leaves the canonical identity intact. A changed counter
	// binds a different preview even if all progress counts are unchanged.
	raw, err := json.Marshal(a)
	if err != nil || string(before) == string(raw) {
		t.Fatal("expected indented checkpoint")
	}
	if err := root.WriteFile("results.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	checkDispatch(t, o, want)
	after, err := root.ReadFile("results.json")
	if err != nil || string(after) != string(raw) {
		t.Fatal("preview rewrote counters")
	}
	a.Trials[j[0].key()][0].Seconds++
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	want.CheckpointID = digest(a)
	checkDispatch(t, o, want)
	o.Configs = "A"
	newID, err := PlanID(o)
	if err != nil {
		t.Fatal(err)
	}
	checkDispatch(t, o, DispatchPreview{
		PlanID: newID, CheckpointID: digest(a), CheckpointPlanID: id, Planned: 2, Unattempted: 2, Eligible: 2, Selected: 2,
	})
}

func TestPreviewDispatchAllAttempted(t *testing.T) {
	o := dispatchOptions(t)
	a, root := dispatchArchive(t, o)
	for _, j := range a.Plan.tasks() {
		a.Trials[j.key()] = []attempt{goodAttempt(j)}
	}
	id := digest(a.Plan)
	want := DispatchPreview{PlanID: id, CheckpointPlanID: id, Planned: 8, Completed: 8}
	check := func() {
		t.Helper()
		if err := saveJSON(root, "results.json", a); err != nil {
			t.Fatal(err)
		}
		want.CheckpointID = digest(a)
		checkDispatch(t, o, want)
	}
	check()
	job := a.Plan.tasks()[0]
	failed := cadenceFailure(job)
	a.Trials[job.key()] = []attempt{failed}
	want.Completed, want.Retryable, want.Eligible, want.Selected, want.SelectedRetries = 7, 1, 1, 1, 1
	check()
	o.RetryFailed, want.Eligible, want.Selected, want.SelectedRetries = false, 0, 0, 0
	check()
	o.RetryFailed = true
	a.Trials[job.key()] = []attempt{failed, failed, failed}
	want.Retryable, want.Exhausted = 0, 1
	check()
}

func TestPreviewDispatchRejectsInvalidOptions(t *testing.T) {
	o := dispatchOptions(t)
	id := digest("example")
	for _, ids := range [][2]string{
		{"", id}, {"private-marker", ""}, {strings.Repeat("A", 64), ""}, {id, " " + id}, {id, id[1:]}, {id + "0", id},
	} {
		bad := o
		bad.ExpectedPlanID, bad.ExpectedCheckpointID = ids[0], ids[1]
		rejectDispatch(t, bad)
	}
	for _, edit := range []func(*Options){
		func(o *Options) { o.MaxNewTrials = -1 },
		func(o *Options) { o.Configs = "private-marker" },
		func(o *Options) { o.Corpus = filepath.Join(o.Corpus, "private-marker") },
		func(o *Options) { o.Report = true },
		func(o *Options) { o.Live = false }, // retry-failed requires live
		func(o *Options) { o.Restricted = true },
	} {
		bad := o
		edit(&bad)
		rejectDispatch(t, bad)
	}
	if _, err := os.Lstat(o.Out); !os.IsNotExist(err) {
		t.Fatal("invalid options created output")
	}
}

func TestPreviewDispatchRejectsUnsafeCheckpoint(t *testing.T) {
	o := dispatchOptions(t)
	a, root := dispatchArchive(t, o)
	if err := saveJSON(root, "private-marker", a); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []string{"private-marker", "missing"} {
		if err := root.Symlink(dst, "results.json"); err != nil {
			t.Fatal(err)
		}
		rejectDispatch(t, o)
		if err := root.Remove("results.json"); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Mkdir("results.json", 0700); err != nil {
		t.Fatal(err)
	}
	rejectDispatch(t, o)
	if err := root.Remove("results.json"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("results.json", []byte(`{"private-marker":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	rejectDispatch(t, o)

	// A historical assessment can be classified as a different plan, but
	// its measurements must still pass counter validation.
	a.Plan.Assessment = "argus-readonly/v0"
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	id, err := PlanID(o)
	if err != nil {
		t.Fatal(err)
	}
	checkDispatch(t, o, DispatchPreview{
		PlanID: id, CheckpointID: digest(a), CheckpointPlanID: digest(a.Plan),
		Planned: 8, Unattempted: 8, Eligible: 8, Selected: 2,
	})
	a.Trials["private-marker"] = []attempt{{}}
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	rejectDispatch(t, o)
	for _, path := range []string{filepath.Join(o.Out, "private-marker"), o.Out + "-link"} {
		bad := o
		bad.Out = path
		if path == o.Out+"-link" {
			if err := os.Symlink(o.Out, path); err != nil {
				t.Fatal(err)
			}
		}
		rejectDispatch(t, bad)
	}
}

// Exercise only the locked read used by Run. No launch or preflight path is
// needed to prove a stale approval cannot return a dispatchable archive.
func TestDispatchPreconditions(t *testing.T) {
	o := dispatchOptions(t)
	a, root := dispatchArchive(t, o)
	lock, err := lockDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	matrix := a.Plan
	id := digest(matrix)
	o.ExpectedPlanID = id
	check := func(opts Options, ok bool) {
		t.Helper()
		if err := opts.validate(); err != nil {
			t.Fatal(err)
		}
		before, readErr := root.ReadFile("results.json")
		if readErr != nil && !os.IsNotExist(readErr) {
			t.Fatal(readErr)
		}
		got, err := opts.loadDispatch(root, matrix)
		if ok {
			if err != nil || digest(got) != digest(a) {
				t.Fatal("matching dispatch precondition refused", err)
			}
		} else if err == nil || got.Trials != nil || strings.Contains(err.Error(), opts.Out) {
			t.Fatal("mismatch returned an archive or exposed the output path")
		}
		after, err := root.ReadFile("results.json")
		if os.IsNotExist(err) != os.IsNotExist(readErr) || string(before) != string(after) {
			t.Fatal("dispatch precondition changed the checkpoint")
		}
	}
	check(o, true)
	changed := o
	changed.ExpectedPlanID = digest("stale plan")
	check(changed, false)
	changed = o
	changed.ExpectedCheckpointID = digest("disappeared")
	check(changed, false)

	// Even a saved empty archive is different from an absent checkpoint.
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	check(o, false)
	o.ExpectedCheckpointID = digest(a)
	check(o, true)
	if candidate, err := PlanID(o); err != nil || candidate != id {
		t.Fatal("dispatch preconditions changed plan identity", err)
	}
	job := matrix.tasks()[0]
	a.Trials[job.key()] = []attempt{goodAttempt(job)}
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	check(o, false)
	o.ExpectedCheckpointID = digest(a)
	check(o, true)
	changed = o
	changed.ExpectedPlanID = digest("different matrix")
	check(changed, false)

	// No preconditions retains the CLI's original matrix and orphan-report
	// protections. Matching the saved ID cannot override a matrix change.
	unbound := o
	unbound.ExpectedPlanID, unbound.ExpectedCheckpointID = "", ""
	check(unbound, true)
	a.Plan.Repeat++
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	o.ExpectedCheckpointID = digest(a)
	check(o, false)
	check(unbound, false)
	if err := root.Remove("results.json"); err != nil {
		t.Fatal(err)
	}
	check(o, false)
	if err := root.WriteFile("summary.json", []byte("sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	check(unbound, false)
	o.ExpectedCheckpointID = ""
	check(o, false)
	data, err := root.ReadFile("summary.json")
	if err != nil || string(data) != "sentinel" {
		t.Fatal("orphan report altered")
	}
}
