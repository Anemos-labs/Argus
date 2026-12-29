package review

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// This inventory is independent of codemap's output. A dependency missed by
// the graph must remain in the denominator. Both twins use the same inventory.
type replayPair struct {
	name, first, second string
	caller, upstream    string
	helper, dataType    string
}

var replayDev = []replayPair{
	{name: "postcard", first: "amber-23", second: "amber-61", dataType: "cards.py"},
	{name: "kite", first: "cedar-31", second: "cedar-84", dataType: "slot.go"},
	{name: "cabinet", first: "coral-42", second: "coral-89", caller: "route.js", upstream: "tour.js"},
	{name: "palette", first: "dune-16", second: "dune-95"},
	{name: "bundle", first: "flint-24", second: "flint-67"},
	{name: "ink", first: "moss-19", second: "moss-28", caller: "ink.go", helper: "layout/layout.go"},
	{name: "diary", first: "olive-29", second: "olive-76", caller: "press.js"},
	{name: "mosaic", first: "salt-33", second: "salt-52", caller: "mosaic.py", helper: "parts/capacity.py"},
}

type replaySnapshot map[string]string

func replaySnapshots(t *testing.T, pair replayPair, id string) (replaySnapshot, replaySnapshot) {
	t.Helper()
	// Never enumerate the corpus or import expectations into the repository.
	fixtures, err := os.OpenRoot("../../benchmarks/fixtures")
	if err != nil {
		t.Fatal("missing fixture directory")
	}
	defer fixtures.Close()
	entry, err := fixtures.Lstat(id)
	if err != nil || !entry.IsDir() {
		t.Fatal("expected a real development fixture directory")
	}
	root, err := fixtures.OpenRoot(id)
	if err != nil {
		t.Fatal("missing development fixture")
	}
	defer root.Close()
	b, err := root.ReadFile("case.json")
	var manifest struct{ ID, Split, Pair string }
	if err != nil || json.Unmarshal(b, &manifest) != nil || manifest.ID != id || manifest.Split != "dev" || manifest.Pair != pair.name {
		t.Fatal("development allowlist no longer matches metadata")
	}
	read := func(rev string) replaySnapshot {
		files := replaySnapshot{}
		left := int64(1 << 20)
		err := fs.WalkDir(root.FS(), rev, func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() > left || strings.ContainsAny(name, "\n\r\t \"\\") {
				return fs.ErrInvalid
			}
			left -= info.Size()
			content, err := root.ReadFile(name)
			if err == nil {
				files[strings.TrimPrefix(name, rev+"/")] = string(content)
			}
			return err
		})
		if err != nil || len(files) == 0 {
			t.Fatal("invalid development snapshot")
		}
		return files
	}
	return read("base"), read("head")
}

// Construct the same two commits as bench.prepare without a checkout, index,
// global Git config, user identity, fixture labels, or original history.
func replayHistory(t *testing.T, before, after replaySnapshot) (dir, base, head string) {
	t.Helper()
	dir, base, head, _ = replayHistoryWithTarget(t, before, after, nil)
	return
}

// An optional target tip and HEAD both descend from the first snapshot.
func replayHistoryWithTarget(t *testing.T, before, after, target replaySnapshot) (dir, base, head, tip string) {
	t.Helper()
	dir = t.TempDir()
	git := func(input string, args ...string) string {
		t.Helper()
		flags := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.allow=never"}
		cmd := exec.CommandContext(t.Context(), "git", append(flags, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("temporary git %s failed", args[0])
		}
		return string(out)
	}
	git("", "init", "--quiet", "--template=", "--initial-branch=main", "--object-format=sha1")
	var stream strings.Builder
	for i, files := range []replaySnapshot{before, after, target} {
		branch := "main"
		if i == 2 {
			if target == nil {
				break
			}
			branch = "target"
		}
		message := []string{"Initial snapshot\n", "Update implementation\n", "Advance target\n"}[i]
		fmt.Fprintf(&stream, "commit refs/heads/%s\nmark :%d\ncommitter Fixture <fixture@example.invalid> 946684800 +0000\ndata %d\n%s\n", branch, i+1, len(message), message)
		if i > 0 {
			stream.WriteString("from :1\n")
		}
		stream.WriteString("deleteall\n")
		for _, name := range slices.Sorted(maps.Keys(files)) {
			fmt.Fprintf(&stream, "M 100644 inline %s\ndata %d\n%s\n", name, len(files[name]), files[name])
		}
		stream.WriteByte('\n')
	}
	git(stream.String()+"done\n", "fast-import", "--quiet", "--done")
	ids := strings.Fields(git("", "rev-parse", "HEAD^", "HEAD"))
	if len(ids) != 2 {
		t.Fatal("missing synthetic history")
	}
	tip = ids[0]
	if target != nil {
		tip = strings.TrimSpace(git("", "rev-parse", "refs/heads/target"))
	}
	return dir, ids[0], ids[1], tip
}

type replayCoverage struct{ total, hint, full, paired, prefix int }

type replayCounts struct {
	changed, direct, upstream, helper, dataType, docs replayCoverage
	packets, clipped, low, high                       int
}

func (c *replayCounts) add(other replayCounts) {
	add := func(to *replayCoverage, from replayCoverage) {
		to.total += from.total
		to.hint += from.hint
		to.full += from.full
		to.paired += from.paired
		to.prefix += from.prefix
	}
	add(&c.changed, other.changed)
	add(&c.direct, other.direct)
	add(&c.upstream, other.upstream)
	add(&c.helper, other.helper)
	add(&c.dataType, other.dataType)
	add(&c.docs, other.docs)
	if c.packets == 0 || other.low < c.low {
		c.low = other.low
	}
	c.high = max(c.high, other.high)
	c.packets += other.packets
	c.clipped += other.clipped
}

func (c replayCounts) log(t *testing.T, arm string) {
	t.Helper()
	t.Logf("%s %s packets=%d diff=%d changed=%d/%d paired=%d direct=%d/%d upstream=%d/%d helper=%d/%d (map=%d) type=%d/%d (map=%d) docs=%d/%d (both=%d) clipped=%d (changed=%d docs=%d) bytes=%d..%d/%d",
		AssessmentVersion(true), arm, c.packets, c.changed.total, c.changed.full, c.changed.total, c.changed.paired,
		c.direct.full, c.direct.total, c.upstream.full, c.upstream.total, c.helper.full, c.helper.total, c.helper.hint,
		c.dataType.full, c.dataType.total, c.dataType.hint, c.docs.full, c.docs.total, c.docs.paired,
		c.clipped, c.changed.prefix, c.docs.prefix, c.low, c.high, briefing.DefaultBytes)
}

// Count exact blobs, never import statements, path mentions or clipped prefixes.
func (c *replayCounts) measure(t *testing.T, panel bool, packet string, pair replayPair, diff changes.Diff, before, after replaySnapshot) {
	t.Helper()
	header := "Optional HEAD excerpts, starting at line 1. Coverage may be limited:\n"
	if panel {
		header = panelExcerptHeader
	}
	prefix, body, ok := strings.Cut(packet, header)
	_, hints, hasDiff := strings.Cut(prefix, diff.Context)
	size := len(header) + len(body)
	if !ok || !hasDiff || size > briefing.DefaultBytes || len(packet) > maxEvidenceSource {
		t.Fatal("missing complete diff or invalid evidence budget")
	}
	if c.packets == 0 || size < c.low {
		c.low = size
	}
	c.packets++
	c.high = max(c.high, size)
	full, prior, clipped := map[string]bool{}, map[string]bool{}, map[string]bool{}
	count := 0
	for line := range strings.Lines(body) {
		count++
		var row evidenceRecord
		if count > maxPanelRecords || len(line) > maxPanelRecord || !strings.HasSuffix(line, "\n") || json.Unmarshal([]byte(line), &row) != nil || row.Text == "" {
			t.Fatal("invalid or oversized evidence row")
		}
		want := after[row.Path]
		switch row.Revision {
		case "":
		case "both":
			if before[row.Path] != want || row.Clipped {
				t.Fatal("incorrect shared revision")
			}
		case "merge_base":
			want = before[row.Path]
			if row.Clipped {
				t.Fatal("partial base record")
			}
		default:
			t.Fatal("unknown revision")
		}
		if row.Revision != "merge_base" && (full[row.Path] || clipped[row.Path]) {
			t.Fatal("duplicate HEAD evidence")
		}
		if row.Clipped {
			c.clipped++
			clipped[row.Path] = true
			if row.Text == want || !strings.HasPrefix(want, row.Text) || !strings.HasSuffix(row.Text, "\n") {
				t.Fatal("clipped record is not a strict complete-line prefix")
			}
			continue
		}
		if row.Text != want {
			t.Fatal("record differs from immutable snapshot")
		}
		if row.Revision != "merge_base" {
			full[row.Path] = true
		}
		if row.Revision != "" {
			if !panel || prior[row.Path] {
				t.Fatal("unexpected prior evidence")
			}
			prior[row.Path] = true
		}
	}
	for name := range prior {
		if !full[name] {
			t.Fatal("unpaired base evidence")
		}
	}
	observe := func(v *replayCoverage, name string) {
		if name == "" {
			return
		}
		if after[name] == "" {
			t.Fatal("coverage inventory out of date")
		}
		v.total++
		if strings.Contains(hints, fmt.Sprintf("%q", name)) {
			v.hint++
		}
		if clipped[name] {
			v.prefix++
		}
		if full[name] {
			v.full++
			if prior[name] {
				v.paired++
			}
		}
	}
	for _, f := range diff.Files {
		if !strings.Contains(diff.Context, f.Path) {
			t.Fatal("changed path absent from numbered diff")
		}
		observe(&c.changed, f.Path)
	}
	observe(&c.direct, pair.caller)
	observe(&c.upstream, pair.upstream)
	observe(&c.helper, pair.helper)
	observe(&c.dataType, pair.dataType)
	for _, name := range []string{"requirements.txt", "README.md"} {
		if after[name] != "" {
			observe(&c.docs, name)
		}
	}
}

func checkReplayPrompts(t *testing.T, cfg Config, base, head string, diff changes.Diff, packet string) {
	t.Helper()
	check := func(goal string) {
		if len(goal) > maxEvidencePrompt || strings.Count(goal, packet) != 1 {
			t.Fatal("worker did not receive exactly one complete packet")
		}
	}
	if cfg.Panel {
		checked := make([]string, len(diff.Files))
		for j, f := range diff.Files {
			checked[j] = f.Path
		}
		vote, _ := json.Marshal(ballot{Checked: checked, Findings: []observation{}})
		votes := map[string]string{}
		for j := range cfg.Team {
			check(panelAssignment(cfg, packet, j))
			votes[fmt.Sprint(j)] = string(vote)
		}
		goal, err := panelCoordinator(cfg, diff, packet, votes)
		if err != nil {
			t.Fatal("synthetic coordinator failed")
		}
		check(goal)
	} else {
		check(boundedGoal(cfg, delegatedPrompt(cfg, base, head, packet)))
	}
}

func replayPacket(t *testing.T, pair replayPair, before, after replaySnapshot, counts *[3]replayCounts) {
	t.Helper()
	dir, base, head := replayHistory(t, before, after)
	diff, err := changes.Read(t.Context(), dir, base, head)
	if err != nil || diff.Partial || diff.Truncated || len(diff.Files) == 0 {
		t.Fatal("incomplete synthetic diff")
	}
	mapping, err := codemap.Analyze(t.Context(), codemap.Request{
		Dir: dir, CacheDir: t.TempDir(), Installation: 1, Repo: "synthetic/project", Base: base, MergeBase: base, Head: head,
	})
	if err != nil || mapping.Partial || mapping.Truncated {
		t.Fatal("incomplete synthetic map")
	}
	for i, arm := range []string{"D", "E", "H"} {
		cfg := evidenceConfig(t.TempDir())
		cfg.Panel, cfg.Balanced, cfg.Calibrated = arm != "D", arm == "H", arm == "H"
		input, err := prepareWorker(t.Context(), cfg, dir, cfg.Work, base, head, diff, &Outcome{Base: base, Map: &mapping})
		if err != nil {
			t.Fatal("packet preparation failed")
		}
		checkReplayPrompts(t, cfg, base, head, diff, input.evidence)
		counts[i].measure(t, cfg.Panel, input.evidence, pair, diff, before, after)
	}
}

func TestRestrictedEvidenceReplayDev(t *testing.T) {
	var aggregate [3]replayCounts
	for _, pair := range replayDev {
		t.Run(pair.name, func(t *testing.T) {
			var counts [3]replayCounts
			for _, id := range []string{pair.first, pair.second} {
				before, after := replaySnapshots(t, pair, id)
				replayPacket(t, pair, before, after, &counts)
			}
			for i, arm := range []string{"D", "E", "H"} {
				c := counts[i]
				c.log(t, arm)
				if c.packets != 2 || c.changed.full != c.packets || c.direct.full != c.direct.total || c.clipped != 0 {
					t.Error("small development trees lost changed or direct caller coverage")
				}
				if arm != "D" && c.changed.paired != c.packets {
					t.Error("missing compact panel comparison")
				}
				aggregate[i].add(c)
			}
		})
	}
	for i, arm := range []string{"D", "E", "H"} {
		aggregate[i].log(t, arm)
	}
}

func TestRestrictedEvidenceReplayPressure(t *testing.T) {
	// A separate stress tree, never counted in the development totals.
	i := slices.IndexFunc(replayDev, func(p replayPair) bool { return p.name == "mosaic" })
	if i < 0 {
		t.Fatal("missing pressure fixture")
	}
	pair := replayDev[i]
	before, after := replaySnapshots(t, pair, pair.first)
	padding := strings.Repeat("# Synthetic sizing line.\n", 350)
	for _, files := range []replaySnapshot{before, after} {
		files["parts/display.py"] += padding
		files["README.md"] = padding
	}
	before["row.py"], after["row.py"] = "ROWS = 2\n"+padding, "ROWS = 3\n"+padding
	var counts [3]replayCounts
	replayPacket(t, pair, before, after, &counts)
	for i, arm := range []string{"D", "E", "H"} {
		c := counts[i]
		c.log(t, arm)
		if c.changed.total != 2 || c.clipped == 0 || c.direct.full != 1 {
			t.Error("pressure case lost a complete diff, clipping or direct caller coverage")
		}
	}
}
