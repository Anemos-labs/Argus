package review

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// Offline experiment only. The selector uses map edges and complete filtered
// records. Fixture inventories are consulted only after the packet is built.
const supplementLimit = 8

// Intentionally narrow for the synthetic trees. Require a Go function/type
// declaration or an ordinary single-line Python declaration with a body.
var (
	supplementImport = regexp.MustCompile(`^(?:from [\w.]+ import|import) [\w., \t]+$`)
	supplementPython = regexp.MustCompile(`^(?:def [a-zA-Z_]\w*\(.*\)(?:[ \t]*->.+)?|class [a-zA-Z_]\w*(?:\(.*\))?):[ \t]*$`)
)

func supplementDefinition(name, text string) bool {
	switch path.Ext(name) {
	case ".py":
		var declared, body bool
		for line := range strings.SplitSeq(text, "\n") {
			line = strings.TrimSuffix(line, "\r")
			trimmed := strings.TrimSpace(line)
			switch {
			case trimmed == "", strings.HasPrefix(trimmed, "#"):
			case !declared && supplementImport.MatchString(line):
			case declared && (line[0] == ' ' || line[0] == '\t'):
				body = true
			case (!declared || body) && supplementPython.MatchString(line):
				declared, body = true, false
			default:
				return false
			}
		}
		return declared && body
	case ".go":
		f, err := parser.ParseFile(token.NewFileSet(), name, text, parser.SkipObjectResolution)
		if err != nil {
			return false
		}
		found := false
		for _, d := range f.Decls {
			switch v := d.(type) {
			case *ast.FuncDecl:
				if v.Body == nil {
					return false
				}
				found = true
			case *ast.GenDecl:
				if v.Tok == token.TYPE {
					found = true
				} else if v.Tok != token.IMPORT {
					return false
				}
			}
		}
		return found
	}
	return false
}

// Read one path through the ordinary filtered briefing. Ignore every implicit
// document. A matching prefix is never proof of equal complete files.
func supplementText(ctx context.Context, req codemap.Request, name string) string {
	if sensitive.MatchString(name) {
		return ""
	}
	var text string
	revs := []string{req.Base, req.Head}
	if req.MergeBase != "" && req.MergeBase != req.Base {
		revs = append(revs, req.MergeBase)
	}
	for _, id := range revs {
		pack, err := briefing.Build(ctx, briefing.Request{
			Dir: req.Dir, Head: id, Changed: []string{name}, MaxBytes: briefing.DefaultBytes,
		})
		if err != nil {
			return ""
		}
		body, err := evidenceRecords(pack)
		if err != nil {
			return ""
		}
		rows, err := evidenceRows(pack.Paths, body)
		if err != nil || len(rows) == 0 || rows[0].Path != name || rows[0].Kind != "changed" || rows[0].Clipped ||
			sensitive.MatchString(rows[0].Text) || (text != "" && text != rows[0].Text) {
			return ""
		}
		text = rows[0].Text
	}
	return text
}

func supplementPacket(t *testing.T, cfg Config, req codemap.Request, report codemap.Report, diff changes.Diff, packet string) string {
	t.Helper()
	if !req.SupportingInputs || !cfg.Restricted || !cfg.FileOnly || !cfg.Panel || report.Head != req.Head || report.Base != req.Base ||
		(req.MergeBase != "" && req.MergeBase != req.Base) ||
		report.Partial || report.Truncated || report.Skipped != 0 || diff.Partial || diff.Truncated {
		return packet
	}
	rows := panelRecords(t, packet)
	names := report.SupportingPaths("", nil)
	callers := 0
	for _, row := range rows {
		if callers >= supplementLimit || len(names) >= supplementLimit {
			break
		}
		if row.Kind != "mapped" || row.Revision != "" || row.Clipped || !slices.Contains(report.ImpactedPaths, row.Path) {
			continue
		}
		callers++
		if row.Text == supplementText(t.Context(), req, row.Path) {
			names = append(names, report.SupportingPaths(row.Path, []byte(row.Text))...)
		}
	}
	return appendSupplement(t, cfg, req, diff, packet, names)
}

func appendSupplement(t *testing.T, cfg Config, req codemap.Request, diff changes.Diff, packet string, names []string) string {
	t.Helper()
	rows := panelRecords(t, packet)
	seen := make(map[string]bool)
	for _, f := range diff.Files {
		seen[f.Path] = true
	}
	for _, row := range rows {
		seen[row.Path] = true
	}
	start := strings.LastIndex(packet, panelExcerptHeader)
	count, checked := len(rows), 0
	for _, name := range names {
		if count >= maxPanelRecords || checked >= supplementLimit {
			break
		}
		if seen[name] || (path.Ext(name) != ".go" && path.Ext(name) != ".py") {
			continue
		}
		seen[name] = true
		checked++
		text := supplementText(t.Context(), req, name)
		if text == "" || !supplementDefinition(name, text) {
			continue
		}
		data, err := json.Marshal(evidenceRecord{Kind: "mapped", Path: name, Text: text, Revision: "both"})
		if err != nil || len(data)+1 > maxPanelRecord || len(packet)-start+len(data)+1 > briefing.DefaultBytes {
			continue
		}
		next := packet + string(data) + "\n"
		if len(next) > maxEvidenceSource || !panelEvidenceFits(cfg, next) {
			continue
		}
		packet = next
		count++
	}
	return packet
}

func TestEvidenceSupplementDev(t *testing.T) {
	var baseline, proposed [2]replayCounts
	var added, extraBytes [2]int
	for _, pair := range replayDev {
		t.Run(pair.name, func(t *testing.T) {
			for _, id := range []string{pair.first, pair.second} {
				before, after := replaySnapshots(t, pair, id)
				dir, fork, head := replayHistory(t, before, after)
				diff, err := changes.Read(t.Context(), dir, fork, head)
				if err != nil || diff.Truncated || diff.Partial {
					t.Fatal("incomplete development diff")
				}
				req := codemap.Request{Dir: dir, CacheDir: t.TempDir(), Installation: 1, Repo: "synthetic/project", Base: fork, Head: head, MergeBase: fork}
				current, err := codemap.Analyze(t.Context(), req)
				if err != nil || current.Partial || current.Truncated || len(current.SupportingPaths("", nil)) != 0 {
					t.Fatal("unexpected baseline map")
				}
				req.SupportingInputs = true
				optIn, err := codemap.Analyze(t.Context(), req)
				if err != nil || optIn.Partial || optIn.Truncated || !slices.Equal(current.ImpactedPaths, optIn.ImpactedPaths) ||
					current.Context(maxEvidenceMap) != optIn.Context(maxEvidenceMap) || current.BalancedPrompt(maxEvidenceMap) != optIn.BalancedPrompt(maxEvidenceMap) {
					t.Fatal("opt-in index changed the visible map")
				}
				for i, arm := range []string{"E", "H"} {
					cfg := evidenceConfig(t.TempDir())
					cfg.Panel, cfg.Balanced, cfg.Calibrated = true, arm == "H", arm == "H"
					input, err := prepareWorker(t.Context(), cfg, dir, cfg.Work, fork, head, diff, &Outcome{Base: fork, Map: &current})
					if err != nil {
						t.Fatal("baseline packet unavailable")
					}
					packet := supplementPacket(t, cfg, req, optIn, diff, input.evidence)
					if !strings.HasPrefix(packet, input.evidence) {
						t.Fatal("supplement displaced existing evidence")
					}
					checkReplayPrompts(t, cfg, fork, head, diff, packet)
					baseline[i].measure(t, true, input.evidence, pair, diff, before, after)
					proposed[i].measure(t, true, packet, pair, diff, before, after)
					fresh := panelRecords(t, packet)[len(panelRecords(t, input.evidence)):]
					for _, row := range fresh {
						if row.Revision != "both" || row.Kind != "mapped" || row.Clipped || (row.Path != pair.helper && row.Path != pair.dataType) {
							t.Fatal("unexpected extra source")
						}
					}
					added[i] += len(fresh)
					extraBytes[i] += len(packet) - len(input.evidence)
					t.Logf("%s added=%d bytes=%d", arm, len(fresh), len(packet)-len(input.evidence))
				}
			}
		})
	}
	for i, arm := range []string{"E", "H"} {
		baseline[i].log(t, arm+" baseline")
		proposed[i].log(t, arm+" supplement")
		t.Logf("%s extra records=%d bytes=%d", arm, added[i], extraBytes[i])
		c := proposed[i]
		if c.helper.full != c.helper.total || c.dataType.full < baseline[i].dataType.hint || c.helper.paired != c.helper.full ||
			c.dataType.paired != c.dataType.full || c.clipped != baseline[i].clipped {
			t.Error("missing complete supporting definition or unexpected clipping")
		}
	}
}

// All boundary inputs below are synthetic. Exercise admission independently
// of discovery so a path filtered out by the map cannot mask a filter failure.
func TestEvidenceSupplementFilters(t *testing.T) {
	const def = "def size(n):\n    return n + 1\n"
	files := replaySnapshot{
		"ok.py": def, "private.py": def, "constant.py": "SIZE = 3\n", "mixed.py": def + "SIZE = 3\n",
		"partial.py": def + strings.Repeat("# synthetic line\n", 400),
		"huge.py":    def + strings.Repeat("# synthetic line\n", 1600),
		"unsafe.py":  def + strings.Repeat("# synthetic line\n", 400) + "password = 'synthetic'\n",
		"invalid.py": def + "\x00", "README.md": def, "broken.go": "package demo\nfunc run(",
		"fork.py": def, "tip.py": def, "head.py": def, "gone.py": def,
	}
	headFiles, tipFiles := maps.Clone(files), maps.Clone(files)
	headFiles["head.py"] += "# different HEAD\n"
	tipFiles["tip.py"] += "# different tip\n"
	files["fork.py"] += "# different merge base\n"
	delete(tipFiles, "gone.py")
	dir, fork, head, tip := replayHistoryWithTarget(t, files, headFiles, tipFiles)
	req := codemap.Request{Dir: dir, Base: tip, Head: head, MergeBase: fork}
	cfg := evidenceConfig(t.TempDir())
	cfg.Panel = true
	appendRows := func(packet string, paths ...string) string {
		return appendSupplement(t, cfg, req, changes.Diff{}, packet, paths)
	}
	if tip == fork || supplementText(t.Context(), req, "ok.py") != def {
		t.Fatal("three-revision control failed")
	}
	for _, name := range []string{"private.py", "partial.py", "huge.py", "unsafe.py", "invalid.py", "head.py", "tip.py", "fork.py", "gone.py", "absent.py"} {
		if supplementText(t.Context(), req, name) != "" {
			t.Error("filtered, incomplete or mismatched candidate was admitted")
		}
	}
	if got := appendRows(panelExcerptHeader, "constant.py", "mixed.py", "broken.go", "README.md"); got != panelExcerptHeader {
		t.Fatal("non-definition or implicit document entered the packet")
	}
	got := appendRows(panelExcerptHeader, "ok.py", "ok.py")
	if len(panelRecords(t, got)) != 1 || appendRows(got, "ok.py") != got {
		t.Fatal("failed to deduplicate candidate or original evidence")
	}
	reserved := changes.Diff{Files: []changes.File{{Path: "ok.py"}}}
	if appendSupplement(t, cfg, req, reserved, panelExcerptHeader, []string{"ok.py"}) != panelExcerptHeader {
		t.Fatal("a changed path was relabeled as an unchanged dependency")
	}
}

func TestEvidenceSupplementBudgets(t *testing.T) {
	const def = "def size(n):\n    return n + 1\n# "
	line := func(row evidenceRecord) string {
		data, err := json.Marshal(row)
		if err != nil {
			t.Fatal("invalid synthetic record")
		}
		return string(data) + "\n"
	}
	files := replaySnapshot{"small.py": def + "\n"}
	var names []string
	for i := range supplementLimit + 1 {
		name := fmt.Sprintf("extra%d.py", i)
		names = append(names, name)
		files[name] = def + "\n"
	}
	for i, name := range []string{"exact.py", "over.py"} {
		size := len(line(evidenceRecord{Path: name, Kind: "mapped", Revision: "both", Text: def + "\n"}))
		files[name] = def + strings.Repeat("x", maxPanelRecord-size+i) + "\n"
	}
	dir, base, head := replayHistory(t, files, files)
	req := codemap.Request{Dir: dir, Base: base, Head: head}
	cfg := evidenceConfig(t.TempDir())
	cfg.Panel = true
	add := func(packet, name string) string {
		return appendSupplement(t, cfg, req, changes.Diff{}, packet, []string{name})
	}
	if len(add(panelExcerptHeader, "exact.py")) != len(panelExcerptHeader)+maxPanelRecord ||
		add(panelExcerptHeader, "over.py") != panelExcerptHeader {
		t.Fatal("per-record budget applied before revision annotation")
	}
	extra := len(add(panelExcerptHeader, "small.py")) - len(panelExcerptHeader)
	if extra <= 1 {
		t.Fatal("missing small control record")
	}
	for _, over := range []int{0, 1} {
		space := briefing.DefaultBytes - len(panelExcerptHeader) - extra + over
		packet := panelExcerptHeader
		for i, n := range []int{space / 2, space - space/2} {
			row := evidenceRecord{Path: fmt.Sprintf("source%d.py", i), Kind: "mapped"}
			row.Text = strings.Repeat("x", n-len(line(row)))
			packet += line(row)
		}
		got := add(packet, "small.py")
		if !strings.HasPrefix(got, packet) || (over == 0 && len(got) != briefing.DefaultBytes) || (over == 1 && got != packet) {
			t.Fatal("optional bytes boundary evicted prior evidence or cut a record")
		}
		packet = strings.Repeat(" ", maxEvidenceSource-len(panelExcerptHeader)-extra+over) + panelExcerptHeader
		got = add(packet, "small.py")
		if (over == 0 && len(got) != maxEvidenceSource) || (over == 1 && got != packet) {
			t.Fatal("source budget exceeded or exact fit declined")
		}
	}
	packet := panelExcerptHeader
	for i := range maxPanelRecords {
		packet += line(evidenceRecord{Path: fmt.Sprintf("source%d.py", i), Kind: "mapped", Text: "pass\n"})
	}
	if add(packet, "small.py") != packet {
		t.Fatal("record-count budget displaced a prior row")
	}
	bounded := appendSupplement(t, cfg, req, changes.Diff{}, panelExcerptHeader, names)
	if rows := panelRecords(t, bounded); len(rows) != supplementLimit || rows[len(rows)-1].Path != names[supplementLimit-1] {
		t.Fatal("candidate count or priority was lost")
	}
}

func TestEvidenceSupplementMosaicGuards(t *testing.T) {
	i := slices.IndexFunc(replayDev, func(p replayPair) bool { return p.name == "mosaic" })
	if i < 0 {
		t.Fatal("missing mosaic fixture")
	}
	pair := replayDev[i]
	for _, scenario := range []string{"control", "advanced-target", "clipped-caller", "partial-helper", "unsafe-helper"} {
		t.Run(scenario, func(t *testing.T) {
			before, after := replaySnapshots(t, pair, pair.first)
			var target replaySnapshot
			padding := strings.Repeat("# synthetic sizing line\n", 250)
			switch scenario {
			case "advanced-target":
				target = maps.Clone(before)
				target["unrelated.py"] = "COUNT = 2\n"
			case "clipped-caller":
				before[pair.caller] += padding
				after[pair.caller] += padding
			case "partial-helper":
				before[pair.helper] += padding
				after[pair.helper] += padding
			case "unsafe-helper":
				before[pair.helper] += "# password = synthetic\n"
				after[pair.helper] += "# password = synthetic\n"
			}
			dir, fork, head, tip := replayHistoryWithTarget(t, before, after, target)
			req := codemap.Request{Dir: dir, Base: tip, MergeBase: fork, Head: head, CacheDir: t.TempDir(), Installation: 1, Repo: "synthetic/project", SupportingInputs: true}
			m, err := codemap.Analyze(t.Context(), req)
			if err != nil || m.Partial || m.Truncated {
				t.Fatal("unexpectedly incomplete synthetic map")
			}
			diff, err := changes.Read(t.Context(), dir, fork, head)
			if err != nil || diff.Partial || diff.Truncated {
				t.Fatal("unexpectedly incomplete synthetic change")
			}
			cfg := evidenceConfig(t.TempDir())
			cfg.Panel = true
			initial, err := cfg.buildEvidence(t.Context(), dir, fork, head, diff, &Outcome{Base: tip, Map: &m})
			if err != nil {
				t.Fatal("synthetic evidence unavailable")
			}
			rows := panelRecords(t, initial)
			caller := slices.IndexFunc(rows, func(r evidenceRecord) bool { return r.Path == pair.caller && r.Kind == "mapped" })
			if caller < 0 || rows[caller].Clipped != (scenario == "clipped-caller") {
				t.Fatal("unexpected synthetic caller condition")
			}
			got := supplementPacket(t, cfg, req, m, diff, initial)
			if scenario != "control" {
				if got != initial {
					t.Fatal("unsupported helper enlarged a packet")
				}
				return
			}
			if got == initial || !strings.HasPrefix(got, initial) {
				t.Fatal("complete mosaic helper missing")
			}
			unchanged := func(q codemap.Request, r codemap.Report, d changes.Diff) {
				if supplementPacket(t, cfg, q, r, d, initial) != initial {
					t.Fatal("supplement accepted partial, unrequested or mismatched evidence")
				}
			}
			disabled := req
			disabled.SupportingInputs = false
			unchanged(disabled, m, diff)
			plain, err := codemap.Analyze(t.Context(), disabled)
			if err != nil {
				t.Fatal("default map unavailable")
			}
			ordinary, err := cfg.buildEvidence(t.Context(), dir, fork, head, diff, &Outcome{Base: tip, Map: &plain})
			if err != nil || ordinary != initial {
				t.Fatal("map opt-in affected the ordinary review path")
			}
			unchanged(req, plain, diff)
			incomplete := m
			incomplete.Partial = true
			unchanged(req, incomplete, diff)
			incomplete = m
			incomplete.Truncated = true
			unchanged(req, incomplete, diff)
			incomplete = m
			incomplete.Head = fork
			unchanged(req, incomplete, diff)
			diff.Truncated = true
			unchanged(req, m, diff)
		})
	}
}
