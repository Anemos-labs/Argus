package mapproof

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type commit struct {
	ref    string
	parent *commit
	files  tree
	mark   int
	oid    string
}

type proposal struct {
	name             string
	base, fork, head *commit
}

type history struct {
	dir              string
	commits          []*commit
	first, tip, main *commit
	cases            []proposal
}

func (h *history) add(ref string, parent *commit, files tree) *commit {
	rev := &commit{ref: ref, parent: parent, files: files, mark: len(h.commits) + 1}
	h.commits = append(h.commits, rev)
	return rev
}

// A private, synthetic Git object database is materialized once per history.
// No commands run against a developer repository, and no branch is checked out.
func (h *history) git(t testing.TB, input *bytes.Buffer, args ...string) string {
	t.Helper()
	command := args[0]
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.allow=never"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = h.dir
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	if input != nil {
		cmd.Stdin = input
	}
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", command, err, data)
	}
	return strings.TrimSpace(string(data))
}

func changed(before, after tree) []string {
	var paths []string
	for name, f := range after {
		if old, ok := before[name]; !ok || old.body != f.body {
			paths = append(paths, name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			paths = append(paths, name)
		}
	}
	slices.Sort(paths)
	return paths
}

func (h *history) build(t testing.TB) {
	t.Helper()
	h.dir = t.TempDir()
	h.git(t, nil, "init", "-q", "--template=", "--initial-branch=main")
	var stream bytes.Buffer
	for _, rev := range h.commits {
		subject := fmt.Sprintf("Synthetic ledger change %d", rev.mark)
		fmt.Fprintf(&stream, "commit refs/heads/%s\nmark :%d\ncommitter Fixture <review@example.invalid> %d +0000\ndata %d\n%s\n",
			rev.ref, rev.mark, 1700000000+rev.mark, len(subject), subject)
		var old tree
		if rev.parent != nil {
			fmt.Fprintf(&stream, "from :%d\n", rev.parent.mark)
			old = rev.parent.files
		}
		for _, p := range changed(old, rev.files) {
			if f, ok := rev.files[p]; ok {
				fmt.Fprintf(&stream, "M 100644 inline %s\ndata %d\n%s\n", p, len(f.body), f.body)
			} else {
				fmt.Fprintf(&stream, "D %s\n", p)
			}
		}
		stream.WriteByte('\n')
	}
	stream.WriteString("done\n")
	h.git(t, &stream, "fast-import", "--quiet", "--export-marks=.git/mapproof.marks")
	raw, err := os.ReadFile(filepath.Join(h.dir, ".git", "mapproof.marks"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(raw)) {
		field, oid, ok := strings.Cut(strings.TrimSpace(line), " ")
		mark, err := strconv.Atoi(strings.TrimPrefix(field, ":"))
		if !ok || err != nil || mark < 1 || mark > len(h.commits) {
			t.Fatalf("unexpected Git mark %q", line)
		}
		h.commits[mark-1].oid = oid
	}
	for _, rev := range h.commits {
		if rev.oid == "" {
			t.Fatal("missing generated commit")
		}
	}
	if h.git(t, nil, "rev-parse", "HEAD") != h.main.oid {
		t.Fatal("default branch must diverge from the release branch")
	}
	for _, pr := range h.cases {
		if h.git(t, nil, "merge-base", pr.base.oid, pr.head.oid) != pr.fork.oid {
			t.Fatalf("%s has the wrong fork point", pr.name)
		}
	}
}

func replace(files tree, m module, old, next plan) {
	for name := range m.render(old) {
		delete(files, name)
	}
	maps.Copy(files, m.render(next))
}

func edit(base tree, group, key string, value int, kinds ...string) tree {
	next := maps.Clone(base)
	for _, lang := range kinds {
		m := module{lang, group}
		p := m.file(key, false)
		item := next[p]
		if item.lang != lang {
			panic("missing fixture input " + p)
		}
		item.body = m.body(key, rule(value))
		next[p] = item
	}
	return next
}

func ledgerHistory(t testing.TB, groups int, withBranches bool) *history {
	t.Helper()
	h := &history{}
	original := baseline(0, groups)
	trunk := h.add("main", nil, edit(original, "north", "tax", 9, languages...))
	const target = "release/ledger"
	h.first = h.add(target, trunk, original)
	oldHead := h.add("topic/ceiling", h.first, edit(original, "north", "limit", 31, languages...))
	h.cases = append(h.cases, proposal{"initial", h.first, h.first, oldHead})
	h.tip = h.first
	// No map operation receives any of these three target updates.
	for stage := 1; stage <= 3; stage++ {
		h.tip = h.add(target, h.tip, baseline(stage, groups))
	}
	h.cases = append(h.cases, proposal{"behind-release", h.tip, h.first, oldHead})
	h.main = h.add("main", trunk, edit(trunk.files, "north", "limit", 50, languages...))
	current := h.add("topic/rebased", h.tip, edit(h.tip.files, "north", "limit", 36, languages...))
	h.cases = append(h.cases, proposal{"rebased", h.tip, h.tip, current})
	if withBranches {
		control := h.add("topic/other-region", h.tip, edit(h.tip.files, "south", "limit", 41, languages...))
		h.cases = append(h.cases, proposal{"other-region", h.tip, h.tip, control})
		// Move a module in every language, drop an existing consumer and
		// introduce a fresh caller plus a test. Before and after links matter.
		move := maps.Clone(h.tip.files)
		for _, lang := range languages {
			p := release(3)
			p.rename("insight", "digest")
			delete(p, "preview")
			p["notice"] = rule(13, "digest")
			p["noticecase"] = check("notice")
			replace(move, module{lang, "north"}, release(3), p)
		}
		relocation := h.add("topic/relocate", h.tip, move)
		h.cases = append(h.cases, proposal{"relocate", h.tip, h.tip, relocation})
		// Reconcile a genuinely divergent target in the same project scope.
		// Change two roots at once. The independent oracle expects 25 test
		// sources here, one more than the 24-item display limit.
		reset := edit(h.main.files, "north", "limit", 30, languages...)
		mainTopic := h.add("topic/main-fix", h.main, edit(reset, "north", "tax", 12, languages...))
		h.cases = append(h.cases, proposal{"switch-to-main", h.main, h.main, mainTopic})
		for g := range groups {
			family := fmt.Sprintf("g%03d", g)
			files := maps.Clone(h.tip.files)
			for i, lang := range languages {
				seed := uint64(500 + g*11 + i)
				p := seeded(seed)
				p["limit"] = rule(1000 + int(seed))
				replace(files, module{lang, family}, seeded(seed), p)
			}
			topic := h.add("topic/"+family, h.tip, files)
			h.cases = append(h.cases, proposal{"seed-" + family, h.tip, h.tip, topic})
		}
		// Changing one language at a time catches cross-project edges
		// masked by a simultaneous update to all six libraries.
		for _, lang := range languages {
			id := "only-" + strings.ToLower(lang)
			single := h.add("topic/"+id, h.tip, edit(h.tip.files, "north", "limit", 38, lang))
			h.cases = append(h.cases, proposal{id, h.tip, h.tip, single})
		}
		// Replay the same old branch after all intervening side branches.
		h.cases = append(h.cases, proposal{"return-to-release", h.tip, h.first, oldHead})
	}
	h.build(t)
	return h
}
