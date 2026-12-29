package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFrozenSnapshot(t *testing.T) {
	a := measured(t, testOptions(t))
	a.Plan.Assessment = "argus-readonly/v0"
	for i, task := range a.Plan.tasks() {
		if i%2 == 0 {
			a.Trials[task.key()][0].Diagnostics = &diagnostics{}
		}
	}
	dir := freeze(t, a)
	file := filepath.Join(dir, "results.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadFrozen(t.Context(), dir)
	if err != nil || got.Identity() != identity(a.Plan) {
		t.Fatal("snapshot mismatch", err)
	}
	for _, task := range a.Plan.tasks() {
		x := got.Attempts(task.arm, task.sample, task.round)
		if len(x) != 1 || x[0].TruePositives != task.sample.Expected {
			t.Fatal("missing cell")
		}
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("snapshot changed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadFrozen(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
	lock, err := lockDirectory(testRoot(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := ReadFrozen(t.Context(), dir); err == nil {
		t.Fatal("read active study")
	}
}

func TestReadFrozenStrictSchema(t *testing.T) {
	a := measured(t, testOptions(t))
	dir := t.TempDir()
	file := filepath.Join(dir, "results.json")
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []string{
		"", `"false_positives":null,`, `"FALSE_POSITIVES":0,`,
		`"false_positives":1,"false_positives":0,`, `"private-marker":0,`,
	} {
		raw := strings.Replace(string(b), `"false_positives":0,`, replacement, 1)
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFrozen(t.Context(), dir); err == nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "private-marker") {
			t.Fatal("malformed snapshot accepted or metadata leaked")
		}
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(freeze(t, a), "results.json"), file); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFrozen(t.Context(), dir); err == nil {
		t.Fatal("followed link")
	}
}
