package localcheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (r repo) local(scope Scope, ref string, local LocalTarget) Report {
	r.t.Helper()
	report, err := Run(r.t.Context(), Request{Dir: r.dir, Scope: scope, Ref: ref, Local: local})
	if err != nil {
		r.t.Fatal(err)
	}
	return report
}

// Exercise each combination of missing, original and edited files at the
// fork, tip, index and working tree. Include files recreated after git rm.
func TestLocalBranchMatchesGit(t *testing.T) {
	r := newRepo(t)
	type versions [4]int
	files := map[string]versions{}
	for i := range 81 {
		files[fmt.Sprintf("file-%02d.ts", i)] = versions{i / 27, i / 9 % 3, i / 3 % 3, i % 3}
	}
	write := func(step int) {
		for name, v := range files {
			if v[step] != 0 {
				r.write(name, fmt.Sprintf("export const marker = %d;\n", v[step]))
			} else if step > 0 && v[step-1] != 0 {
				if err := os.Remove(filepath.Join(r.dir, name)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	write(0)
	r.save()
	fork := r.cmd("rev-parse", "HEAD")
	r.cmd("branch", "feature")
	r.write("upstream.ts", "export const upstream = true;\n")
	r.save()
	base := r.cmd("rev-parse", "HEAD")
	r.cmd("switch", "-q", "feature")
	write(1)
	r.save()
	head := r.cmd("rev-parse", "HEAD")
	write(2)
	r.cmd("add", "--all")
	index := r.cmd("write-tree")
	write(3)
	// git diff can refresh index stats even with optional locks off. Get
	// both reference results before checking that Argus leaves Git alone.
	paths := func(extra ...string) []string {
		args := []string{"diff", "--merge-base", "--name-only", "--no-renames"}
		args = append(args, extra...)
		return strings.Split(r.cmd(append(args, "main", "--")...), "\n")
	}
	expected := map[LocalTarget][]string{Index: paths("--cached"), Worktree: paths()}
	readIndex := func() []byte {
		data, err := os.ReadFile(filepath.Join(r.dir, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before, objects := readIndex(), r.cmd("count-objects", "-v")
	unchanged := func(step string) {
		t.Helper()
		if !bytes.Equal(readIndex(), before) {
			t.Fatalf("%s changed index", step)
		}
		if after := r.cmd("count-objects", "-v"); objects != after {
			t.Fatalf("%s changed object store\n%s\n%s", step, objects, after)
		}
		if head != r.cmd("rev-parse", "HEAD") {
			t.Fatalf("%s changed HEAD", step)
		}
	}
	for _, target := range []LocalTarget{Index, Worktree} {
		result := r.local(Base, "main", target)
		unchanged("check " + string(target))
		w := result.Workspace
		if w == nil || w.Target != target || w.Unavailable || w.Omitted != 0 || result.Gaps ||
			result.Head != head || result.BaseCommit != base || result.MergeBase != fork || result.Review == nil {
			t.Fatalf("%s did not preserve the selected local target and the fork", target)
		}
		if target == Index {
			if result.AfterTree != index || w.Unstaged != 0 || w.Split != 0 {
				t.Fatal("a staged preview included later edits")
			}
		}
		want := expected[target]
		var got []string
		for _, change := range result.Changes {
			got = append(got, change.Path)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s comparison differs from git diff --merge-base\ngot %v\nwant %v", target, got, want)
		}
		states := make(map[string]WorkspaceFile)
		for name, v := range files {
			if target == Index || v[2] == 0 {
				v[3] = v[2] // untracked replacements stay outside the snapshot
			}
			if v[0] != v[1] || v[1] != v[2] || v[2] != v[3] {
				states[name] = WorkspaceFile{Path: name, Committed: v[0] != v[1], Staged: v[1] != v[2],
					Unstaged: v[2] != v[3], Restored: v[0] == v[3]}
			}
		}
		for _, f := range w.Files {
			if f != states[f.Path] {
				t.Fatalf("wrong stages for %s: %+v want %+v", f.Path, f, states[f.Path])
			}
			delete(states, f.Path)
		}
		if len(states) != 0 {
			t.Fatal("missed local edits", states)
		}
		scan := r.local(Scan, "main", target)
		unchanged("scan " + string(target))
		if scan.Comparison == nil || scan.MergeBase != fork || scan.AfterTree != result.AfterTree ||
			scan.Workspace == nil || !slices.Equal(scan.Workspace.Files, w.Files) {
			t.Fatal("branch scan disagrees with check")
		}
		standalone := r.local(Scan, "", target)
		unchanged("scan without base " + string(target))
		if standalone.AfterTree != scan.AfterTree || standalone.BeforeTree != scan.AfterTree ||
			standalone.Workspace.Committed != 0 || standalone.Comparison != nil || standalone.MergeBase != "" {
			t.Fatal("a single local scan included an unrequested baseline")
		}
	}
}

func TestWorkspaceWithoutNetDiffStillShowsTheNextCommit(t *testing.T) {
	r := newRepo(t)
	r.write("price.ts", "export const price = 9;\n")
	r.save()
	r.write("price.ts", "export const price = 8;\n")
	r.cmd("add", "price.ts")
	r.write("price.ts", "export const price = 9;\n")
	v := r.report(Tracked)
	w := v.Workspace
	if v.Review != nil || v.Gaps || len(v.Changes) != 0 || w == nil || w.Split != 1 || w.Restored != 1 ||
		w.Staged != 1 || w.Unstaged != 1 || len(w.Files) != 1 || !w.Files[0].Restored || w.Files[0].Path != "price.ts" {
		t.Fatalf("unexpected empty comparison: %+v", w)
	}
	if v := r.local(Base, "main", Index); len(v.Changes) != 1 || v.Workspace.Restored != 0 {
		t.Fatal("hidden staged edit not reviewable")
	}
}

func TestLocalScanUnbornHeadAndIntentToAdd(t *testing.T) {
	r := newRepo(t)
	r.write("tax.ts", "export const tax = 0;\n")
	r.write("tax.test.ts", "export {tax} from './tax';\n")
	r.cmd("add", "tax.ts")
	r.cmd("add", "-N", "tax.test.ts")
	for _, target := range []LocalTarget{Index, Worktree} {
		report := r.local(Scan, "", target)
		if report.Head != "" || report.Workspace.Staged != 1 || report.Workspace.Unavailable ||
			report.Map.Files != report.Map.Tests+1 || (report.Map.Tests == 1) != (target == Worktree) {
			t.Fatalf("unexpected first scan %s: %+v", target, report.Map)
		}
	}
}

func TestWorkspaceNeverExposesUnrepresentablePaths(t *testing.T) {
	r := newRepo(t)
	r.write("cart.ts", "export const id = 0;\n")
	r.save()
	r.write("bad\nlabel", "placeholder\n")
	r.cmd("add", "--all")
	report := r.local(Base, "main", Index)
	raw, err := json.Marshal(report)
	if err != nil || !report.Gaps || report.Workspace == nil || !report.Workspace.Unavailable ||
		bytes.Contains(raw, []byte(`bad\nlabel`)) || bytes.Contains(raw, []byte("placeholder")) {
		t.Fatal("could not keep omitted path anonymous")
	}
}

func TestWorkspaceLimitKeepsCountsAndLateRestoredEdits(t *testing.T) {
	r := newRepo(t)
	r.write("z.ts", "export const last = 1;\n")
	r.save()
	r.cmd("switch", "-qc", "work")
	r.write("z.ts", "export const last = 2;\n")
	r.save()
	r.cmd("restore", "--source=main", "--staged", "z.ts")
	blob := r.cmd("hash-object", "-w", "--stdin")
	var entries bytes.Buffer
	for i := range 1001 {
		fmt.Fprintf(&entries, "100644 %s\tf%04d.ts\x00", blob, i)
	}
	if _, err := r.run(t.Context(), entries.Bytes(), 256, "update-index", "-z", "--index-info"); err != nil {
		t.Fatal(err)
	}
	req := Request{Dir: r.dir, Scope: Base, Ref: "main", Local: Index}
	s, err := capture(t.Context(), req, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := s.workspace(t.Context(), req)
	if w.Committed != 1 || w.Staged != 1002 || w.Restored != 1 || w.Omitted != 2 || len(w.Files) != 1000 ||
		w.Files[0].Path != "z.ts" || !w.Files[0].Restored || w.Files[999].Path != "f0998.ts" {
		t.Fatal("staging detail limit hid a restored file or reduced the totals")
	}
}
