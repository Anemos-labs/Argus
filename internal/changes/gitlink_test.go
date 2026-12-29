package changes

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The synthetic index contains external IDs with no corresponding local
// objects. Build commits directly from the index, without checkout or fetch.
func (r repo) treeCommit(t *testing.T) string {
	t.Helper()
	tree := r.git(t, "write-tree", "--missing-ok")
	return r.git(t, "commit-tree", tree, "-m", "Synthetic tree")
}

func TestGitlinkOmissionsRetainOnlyTheWarning(t *testing.T) {
	r := fixture(t)
	base := r.treeCommit(t)
	id := strings.Repeat("c", 40)
	r.entry(t, "160000", id, "hidden\npath")
	invalid := r.read(t, base, r.treeCommit(t))
	if !invalid.Partial || invalid.InventoryComplete || !invalid.Truncated || len(invalid.Files) != 0 || invalid.Context != "" ||
		!slices.Equal(invalid.Gitlinks(), []string{""}) {
		t.Fatal("unsafe path exposed or pointer warning lost")
	}
	r.git(t, "update-index", "--force-remove", "--", "hidden\npath")
	const count = 530
	for i := range count {
		r.put(t, fmt.Sprintf("a-%03d", i), "ordinary\n")
	}
	r.git(t, "add", "-A")
	r.entry(t, "160000", id, "z/late")
	over, err := ReadReview(t.Context(), string(r), base, r.treeCommit(t))
	if err != nil || over.Partial || !over.InventoryComplete || !over.Truncated || len(over.Files) != count+1 ||
		len(over.Pieces) != count+1 || !slices.Equal(over.Gitlinks(), []string{"z/late"}) {
		t.Fatal("late pointer was omitted from the inventory")
	}
	last := over.Pieces[count]
	if !strings.Contains(last.Context, "head gitlink "+id) || last.Truncated || !slices.Equal(last.Gitlinks(), []string{"z/late"}) {
		t.Fatal("late pointer lost its independent metadata")
	}
}

func (r repo) entry(t *testing.T, mode, id, path string) {
	t.Helper()
	r.git(t, "update-index", "--add", "--cacheinfo", mode+","+id+","+path)
}

func TestGitlinkLifecycleUsesOnlyTreeMetadata(t *testing.T) {
	r := fixture(t)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const orig = "runtime/engine"
	const next = "alternate/core"
	empty := r.treeCommit(t)
	r.entry(t, "160000", a, orig)
	added := r.treeCommit(t)
	r.entry(t, "160000", b, orig)
	updated := r.treeCommit(t)
	r.git(t, "update-index", "--force-remove", "--", orig)
	r.entry(t, "160000", b, next)
	moved := r.treeCommit(t)
	for _, tc := range []struct {
		base, head, before, after string
		count                     int
	}{
		{empty, added, "", a, 1},
		{added, updated, a, b, 1},
		{updated, moved, b, b, 2},
		{moved, empty, b, "", 1},
	} {
		d := r.read(t, tc.base, tc.head)
		if d.Partial || d.Truncated || len(d.Files) != tc.count ||
			strings.Count(d.Context, "External contents were not inspected") != tc.count {
			t.Fatalf("missing pointer metadata: %q", d.Context)
		}
		for _, f := range d.Files {
			if !f.Gitlink || f.Evidence || len(f.Lines) != 0 || f.Path != orig && f.Path != next {
				t.Fatalf("pointer treated as source: %+v", f)
			}
			if _, ok := d.Quote(f.Path, 1); ok {
				t.Fatal("gitlink gained an anchor")
			}
		}
		for side, id := range map[string]string{"base": tc.before, "head": tc.after} {
			if strings.Contains(d.Context, side+" gitlink "+id) != (id != "") {
				t.Fatalf("wrong %s pointer in %q", side, d.Context)
			}
		}
		ss, partial, err := Snapshots(t.Context(), string(r), tc.base, tc.head, func(string) bool { return true })
		if err != nil || !partial || len(ss) != 0 {
			t.Fatal("gitlink incorrectly supplied as manifest bytes")
		}
	}
}

func TestGitlinkTransitionsPreserveSourceAndFailClosed(t *testing.T) {
	r := fixture(t)
	const name = "pkg/component.go"
	gitlink := strings.Repeat("a", 40)
	r.entry(t, "160000", gitlink, name)
	pointer := r.treeCommit(t)
	r.put(t, "text", "package component\n")
	blob := r.git(t, "hash-object", "-w", "text")
	r.entry(t, "100644", blob, name)
	regular := r.treeCommit(t)
	old := r.read(t, regular, pointer)
	assertFile(t, old, name, false)
	if old.Partial || !old.Files[0].Gitlink || !strings.Contains(old.Context, "-1|package component") {
		t.Fatal("lost text replaced by pointer")
	}
	new := r.read(t, pointer, regular)
	assertFile(t, new, name, true, [2]int{1, 1})
	if v, ok := new.Quote(name, 1); !ok || v != "package component" || new.Partial || !new.Files[0].Gitlink {
		t.Fatal("lost verified text replacing pointer")
	}
	r.entry(t, "160000", gitlink, name)
	r.entry(t, "100644", blob, "elsewhere.go")
	moved := r.treeCommit(t)
	assertFile(t, r.read(t, regular, moved), "elsewhere.go", false, [2]int{1, 1})
	assertFile(t, r.read(t, moved, regular), name, false, [2]int{1, 1})
	r.git(t, "update-index", "--force-remove", "--", "elsewhere.go")
	for _, tc := range []struct{ mode, content string }{
		{"120000", "target"}, {"100644", "bad\x00text"}, {"100644", strings.Repeat("z", maxBlob+1)},
	} {
		r.put(t, "text", tc.content)
		r.entry(t, tc.mode, r.git(t, "hash-object", "-w", "text"), name)
		unsupported := r.treeCommit(t)
		for _, pair := range [][2]string{{pointer, unsupported}, {unsupported, pointer}} {
			d := r.read(t, pair[0], pair[1])
			assertFile(t, d, name, false)
			if !d.Partial || !d.Files[0].Gitlink {
				t.Fatalf("ignored unsupported side of transition with mode %s", tc.mode)
			}
		}
	}
}
