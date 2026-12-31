package briefing

import (
	"cmp"
	"context"
	"math/bits"
	"path"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// Focus contains only this assignment's edits and map hints. A hint can
// improve ranking but cannot add a file to the screened revision.
type Focus struct {
	Patch        changes.Diff
	Changed      []string      // admitted edits across all passes, including this assignment
	RelatedEdits []RelatedEdit // whole edits assigned to another pass
	Neighbors    []string
	Consumers    map[string][]string // outside file to the edits it references on HEAD
	LostTests    []string            // current files where an assigned edit may affect a test path
	Tests        []string
	Links        func(string, string) bool        // direct code reference in the proposed revision
	LaunchOffset func(string, string) (int, bool) // anchor within an already selected script launcher
	TestRoutes   [][]string                       // from a test through screened callers to an edit
	Together     []string                         // current paths often edited with an assigned file
}

func category(name string, test bool) string {
	lower := strings.ToLower(name)
	ext := path.Ext(lower)
	switch ext {
	case ".md", ".mdx", ".rst", ".adoc", ".asciidoc", ".mdoc", ".txt":
		return "docs"
	}
	if documentation(path.Base(name)) {
		return "docs"
	}
	stem := strings.TrimSuffix(path.Base(lower), ext)
	if test || ext == ".phpt" || strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") ||
		strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") ||
		strings.Contains("/"+lower, "/tests/") || strings.Contains("/"+lower, "/__tests__/") ||
		strings.Contains("/"+lower, "/test/") {
		return "test"
	}
	return "source"
}

type candidate struct {
	location
	score  int
	calls  uint32 // one bit per matched name, up to maxSymbols
	linked bool
}

func (focus Focus) linkedCall(path string, term symbol) bool {
	return focus.Links != nil && slices.ContainsFunc(term.declarations, func(p string) bool { return focus.Links(path, p) })
}

// A popular API can have enough uses for the frequency discount to
// remove every caller when the local dependency graph is incomplete.
// Keep likely uses of a distinctive changed declaration in the same
// language as weak text matches. Never claim a graph link from a spelling.
func (term symbol) distinctiveIn(file string) bool {
	return len(term.name) >= 8 && len(term.declarations) > 0 &&
		(strings.Contains(term.name, "_") || strings.IndexAny(term.name[1:], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") >= 0) &&
		slices.ContainsFunc(term.declarations, func(target string) bool { return languageGroup(target) == languageGroup(file) })
}

func compareCandidates(a, b candidate) int {
	return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.f.name, b.f.name))
}

func promote(list []candidate, i int) {
	pick := list[i]
	copy(list[1:i+1], list[:i])
	list[0] = pick
}

// Avoid filling the excerpt budget with uses of the same function.
// Each move accounts for at least one more of maxSymbols names. Keep
// the original text ranking for ties and all remaining candidates.
func distinctCalls(list []candidate) {
	var covered uint32
	for i := range list {
		best, count := i, 0
		for j := i; j < len(list); j++ {
			if n := bits.OnesCount32(list[j].calls &^ covered); n > count {
				best, count = j, n
			}
		}
		if count == 0 {
			return
		}
		covered |= list[best].calls
		promote(list[i:], best-i)
	}
}

// Surface direct consumers of several edits before spending all the
// available room on one popular function. Favor a real call over a file
// reference when coverage ties. Preserve the relevance order on ties.
func prioritizeConsumers(list []candidate, edges map[string][]string) {
	if len(edges) == 0 {
		return
	}
	seen := make(map[string]bool)
	for i := range min(4, len(list)) {
		best, coverage, calls := -1, 0, 0
		for j := i; j < len(list); j++ {
			targets := edges[list[j].f.name]
			if len(targets) == 0 {
				continue
			}
			fresh := 0
			for _, name := range targets {
				if !seen[name] {
					fresh++
				}
			}
			n := bits.OnesCount32(list[j].calls)
			if best < 0 || fresh > coverage || fresh == coverage && n > calls {
				best, coverage, calls = j, fresh, n
			}
		}
		if best < 0 {
			break
		}
		promote(list[i:], best-i)
		for _, name := range edges[list[i].f.name] {
			seen[name] = true
		}
	}
}

// Collect edits that can share a window. A dense group of changes
// outranks an isolated import. Give each file one turn before spending
// more space on other parts of that file.
func (l *Library) editLocations(files []changes.File) []candidate {
	var rounds [maxOutputFiles][]candidate
	for _, edit := range files {
		f := l.byPath[edit.Path]
		if f == nil || len(f.data) == 0 {
			continue
		}
		var picks []candidate
		line, offset := 1, 0
		first, start := 0, 0
		for _, r := range edit.Lines {
			// HEAD ranges arrive in order. Don't rescan long files.
			if r[0] < line {
				continue
			}
			next := lineOffset(f.data[offset:], r[0]-line+1)
			if next < 0 {
				break
			}
			line, offset = r[0], offset+next
			// Allow some space on both sides of each group for the
			// enclosing code. Cap the work even on generated patches.
			if len(picks) == 0 || line-first > 48 || offset-start > 1536 {
				if len(picks) == len(rounds) {
					break
				}
				picks = append(picks, candidate{location: location{f: f, kind: "changed"}})
				first, start = line, offset
			}
			p := &picks[len(picks)-1]
			p.offset = start + lineOffset(f.data[start:], 1+(line-first)/2)
			p.score++
		}
		slices.SortStableFunc(picks, compareCandidates)
		for i, p := range picks {
			rounds[i] = append(rounds[i], p)
		}
	}
	var out []candidate
	for _, group := range rounds {
		out = append(out, group...)
	}
	return out
}

// Collect one match per symbol per file. Rank uncommon names above generic
// helpers. Sharing the scan between all terms keeps memory independent of
// the number of occurrences in any individual blob.
func (l *Library) related(ctx context.Context, focus Focus) (map[string][]candidate, error) {
	const minTextScore = 180
	terms := l.terms(focus.Patch)
	group := map[string][]candidate{}
	assigned := make(map[string]bool)
	for _, target := range focus.Patch.Files {
		assigned[target.Path] = true
	}
	group["changed"] = l.editLocations(focus.Patch.Files)
	links := l.testLinks(focus, assigned)
	guidance, err := l.guidance(ctx, focus, terms, assigned)
	if err != nil {
		return nil, err
	}
	group["guidance"] = guidance
	type hit struct {
		index, offset, quality, strength int
		code                             int
		call, likely                     bool
	}
	hits := make([][]hit, len(l.files))
	frequency := make([]int, len(terms))
	err = l.scan(ctx, func(f *file) bool {
		if assigned[f.name] || isGuide(f.name) {
			return false
		}
		if f.data != nil {
			return true
		}
		return slices.ContainsFunc(terms, func(term symbol) bool { return possible(f.pages, term.name) })
	}, func(i int, f *file, data []byte) {
		for j, term := range terms {
			// Short names such as Run need a direct file link before
			// they can compete with more distinctive names.
			if len(term.name) < 4 && !focus.linkedCall(f.name, term) {
				continue
			}
			offset, quality := term.find(data)
			if offset < 0 {
				continue
			}
			h := hit{index: j, offset: offset, quality: quality}
			linked := quality == 3 && focus.linkedCall(f.name, term)
			if linked || quality == 3 && term.distinctiveIn(f.name) {
				// Skip declarations and leading comments, including a
				// commented-out call above the real one.
				if pos, rank := useOffset(f.name, data, term.name); rank == 3 {
					h.offset, h.call, h.likely = pos, linked, !linked
				}
			}
			// Resolve code positions while the bytes are available, so
			// a caller outside the cache doesn't point at an import.
			h.code = h.offset
			if !h.call && (links.tests[f.name] != nil || links.via[f.name] ||
				len(focus.Consumers[f.name]) > 0 || slices.Contains(focus.Neighbors, f.name) || slices.Contains(focus.LostTests, f.name)) &&
				!codeLine(data, h.offset) {
				h.code = term.nextCode(data, h.offset)
			}
			hits[i] = append(hits[i], h)
			frequency[j]++
		}
	})
	if err != nil {
		return nil, err
	}
	for i, f := range l.files {
		if assigned[f.name] || isGuide(f.name) {
			continue
		}
		best, score, offset, anchor := 0, 0, 0, -1
		var calls uint32
		center, direct := 0, 0
		for j, h := range hits[i] {
			weight := terms[h.index].weight
			// Discount ubiquitous names. Multiple distinct matches still
			// matter, especially for requirements prose and test suites.
			strength := 100 * weight * (h.quality + 2) / (frequency[h.index] + 4)
			if h.likely {
				strength = max(strength, minTextScore)
			}
			if terms[h.index].subject && weight >= 6 {
				strength *= 3
			}
			if terms[h.index].topic && strings.Contains(strings.ToLower(path.Base(f.name)), terms[h.index].name) {
				strength += 600
			}
			hits[i][j].strength = strength
			score += strength / 12
		}
		// Prefer several related terms within one excerpt. File-wide
		// overlap alone rewards the longest, broadest helper files.
		for j, h := range hits[i] {
			strength := h.strength
			for k, other := range hits[i] {
				if j != k && max(h.offset, other.offset)-min(h.offset, other.offset) < 1024 {
					strength += other.strength / 2
				}
			}
			if h.call {
				if calls == 0 || strength > direct {
					direct, center = strength, h.offset
				}
				calls |= 1 << h.index
			}
			if strength > best {
				best, offset, anchor = strength, h.offset, j
			}
		}
		neighbor := len(focus.Consumers[f.name]) > 0 || slices.Contains(focus.Neighbors, f.name)
		lost := slices.Contains(focus.LostTests, f.name)
		recurring := slices.Contains(focus.Together, f.name)
		match := links.tests[f.name]
		if calls == 0 && !neighbor && !lost && !recurring && match == nil && !links.via[f.name] && best < minTextScore {
			continue
		}
		score += best
		if neighbor || match != nil && len(match.route) == 2 {
			score += 160
		} else if lost || match != nil || links.via[f.name] {
			score += 120
		} else if recurring {
			// Give a current test or caller with no matching symbols a
			// chance after stronger matches and direct dependencies.
			score += 80
		}
		k := category(f.name, match != nil || slices.Contains(focus.Tests, f.name))
		if calls > 0 {
			// Use the call as the anchor even for another pass's edit.
			// Reserve the extra priority for files outside the PR.
			offset = center
		}
		linked := calls > 0 || neighbor || match != nil || links.via[f.name] || lost
		if linked && slices.Contains(focus.Changed, f.name) {
			calls, linked = 0, false
		}
		if linked && calls == 0 && anchor >= 0 && k != "docs" {
			if pos := hits[i][anchor].code; pos >= 0 {
				offset = pos
			} else {
				strongest := 0
				for _, h := range hits[i] {
					if h.strength > strongest && h.code == h.offset {
						strongest, offset = h.strength, h.offset
					}
				}
			}
		}
		group[k] = append(group[k], candidate{location: location{f: f, offset: offset, kind: k}, score: score, calls: calls, linked: linked})
	}
	for _, k := range []string{"source", "test", "docs"} {
		slices.SortFunc(group[k], compareCandidates)
		distinctCalls(group[k])
	}
	prioritizeConsumers(group["source"], focus.Consumers)
	links.prioritize(group, focus.LaunchOffset)
	group["related"], err = l.relatedChanges(ctx, focus, assigned, terms)
	if err != nil {
		return nil, err
	}
	for k, list := range group {
		group[k], err = l.hydrate(ctx, list)
		if err != nil {
			return nil, err
		}
	}
	return group, nil
}

// MaxReviewBytes is shared between current code and requested excerpts.
// The separate Build and standalone assessment limits stay unchanged.
const (
	MaxReviewBytes = 40 << 10
	MaxDeepBytes   = 72 << 10
)

// Related alternates between edits, callers or dependencies, tests, local
// guidance and docs. Many changes or callers cannot crowd out every test.
func (l *Library) Related(ctx context.Context, focus Focus, budget int) (RelatedSelection, error) {
	if err := ctx.Err(); err != nil {
		return RelatedSelection{}, err
	}
	b := selectionBuilder{limit: min(MaxDeepBytes, budget)}
	if budget <= 0 || focus.Patch.OmitExcerpts || focus.Patch.Truncated || focus.Patch.Partial || len(focus.Patch.Files) == 0 {
		return RelatedSelection{}, nil
	}
	view, err := l.forFocus(ctx, focus)
	if err != nil {
		return RelatedSelection{}, err
	}
	groups, err := view.related(ctx, focus)
	if err != nil {
		return RelatedSelection{}, err
	}
	result := RelatedSelection{source: groups["source"], tests: groups["test"]}
	share := min(maxExcerpt, max(1024, b.limit/6))
	shown := b.addRelated(groups["related"])
	normal := share
	if len(shown) > 0 {
		// A live search can reserve a third for follow-up requests.
		// Aim for two rounds of edit, code, test and documentation
		// excerpts in the initial selection even with many peers.
		normal = min(share, max(768, (b.limit*2/3-b.body.Len())/8))
	}
fill:
	for more := true; more; {
		more = false
		for _, k := range []string{"changed", "source", "test", "guidance", "docs"} {
			list := groups[k]
			for len(list) > 0 && shown[list[0].f.name] {
				list = list[1:]
			}
			groups[k] = list
			if len(list) == 0 {
				continue
			}
			if b.limit-b.body.Len() < 128 || len(b.spans) >= maxOutputFiles {
				b.limited = true
				break fill
			}
			// Leave space for another caller or test when a chain is
			// competing with other files. Keep more lines around multiple
			// calls and let a single long line use its original allowance.
			room := normal
			if (len(focus.TestRoutes) > 0 || k == "changed") && len(list) > 1 {
				switch {
				case k == "changed":
					room = min(room, 2048)
				case (k == "test" || k == "source") && bits.OnesCount32(list[0].calls) < 2:
					room = min(room, 3264)
				}
			}
			if k == "source" && len(list) > 1 && len(focus.Consumers[list[0].f.name]) != 0 && bits.OnesCount32(list[0].calls) < 2 {
				room = min(room, 1600)
			}
			limited := b.limited
			if !b.add(list[0].location, room) && room < share {
				b.limited = limited
				b.add(list[0].location, share)
			}
			groups[k] = list[1:]
			more = more || len(list) > 1
		}
	}
	result.Selection = b.selection()
	return result, ctx.Err()
}
