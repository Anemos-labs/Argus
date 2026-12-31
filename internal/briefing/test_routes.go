package briefing

import (
	"bytes"
	"slices"
)

type testMatch struct {
	route   []string // shortest route
	edits   []string // distinct assigned edits reached
	changed bool
}

type testLinks struct {
	tests map[string]*testMatch
	via   map[string]bool
}

// A path hint cannot introduce a new file. Recheck the whole route,
// including intermediate callers, against this search and assignment.
func (l *Library) testLinks(focus Focus, assigned map[string]bool) testLinks {
	if len(focus.TestRoutes) == 0 {
		return testLinks{}
	}
	p := testLinks{tests: make(map[string]*testMatch), via: make(map[string]bool)}
	changed := make(map[string]bool, len(focus.Changed))
	for _, name := range focus.Changed {
		changed[name] = true
	}
	for _, route := range focus.TestRoutes {
		if len(route) < 2 || len(route) > 4 || assigned[route[0]] || !assigned[route[len(route)-1]] ||
			slices.ContainsFunc(route, func(name string) bool { return !l.Contains(name) || isGuide(name) }) {
			continue
		}
		test := route[0]
		match := p.tests[test]
		if match == nil {
			match = &testMatch{route: route, changed: changed[test]}
			p.tests[test] = match
		}
		if edit := route[len(route)-1]; !slices.Contains(match.edits, edit) {
			match.edits = append(match.edits, edit)
		}
		if len(route) < len(match.route) {
			match.route = route
		}
		for _, path := range route[1 : len(route)-1] {
			p.via[path] = true
		}
	}
	return p
}

// Pick a use in the body of a caller rather than the first mention in
// its imports. This only ranks a window inside an already selected file.
func useOffset(file string, data []byte, name string) (int, int) {
	if !validSymbol(name) {
		return -1, 0
	}
	lang := languageGroup(file)
	best, quality, seen := -1, 0, 0
	for pos, rank := range identifiers(data, name) {
		if seen == 32 {
			break
		}
		seen++
		if rank <= quality {
			continue
		}
		if score, def := lookupScore(lang, data, pos, rank); score == 0 || def {
			continue
		}
		start := bytes.LastIndexByte(data[:pos], '\n') + 1
		prefix := bytes.TrimSpace(data[start:pos])
		if bytes.HasPrefix(prefix, []byte("import ")) || bytes.HasPrefix(prefix, []byte("from ")) {
			continue
		}
		best, quality = pos, rank
		if quality == 3 {
			break
		}
	}
	return best, quality
}

// Bring in a connected test from outside this PR first. Prefer tests
// reaching several edits, then shorter paths, then the normal text score.
// Give a second test priority only when it reaches a different edit
// and wouldn't displace a likely call to a changed function.
func (p testLinks) prioritize(group map[string][]candidate, launch func(string, string) (int, bool)) {
	tests := group["test"]
	var covered []string
	for slot := range 2 {
		if slot == 1 && len(tests) > 0 && tests[0].calls > 0 {
			return
		}
		best, count := -1, 0
		var chosen *testMatch
		for i, c := range tests {
			m := p.tests[c.f.name]
			if m == nil || m.changed && covered != nil {
				continue
			}
			n := 0
			for _, edit := range m.edits {
				if !slices.Contains(covered, edit) {
					n++
				}
			}
			if n == 0 || chosen != nil && m.changed && !chosen.changed {
				continue
			}
			if chosen == nil || m.changed != chosen.changed || n > count || n == count && len(m.route) < len(chosen.route) {
				best, count, chosen = i, n, m
			}
		}
		if chosen == nil {
			return
		}
		promote(tests, best)
		if covered == nil {
			traceTest(group, chosen.route, launch)
		}
		covered = chosen.edits
		tests = tests[1:]
	}
}

// Find the candidate wherever it was classified. A caller may itself
// be one of the assigned changes.
func routeCandidate(group map[string][]candidate, name string) ([]candidate, int) {
	for _, kind := range []string{"changed", "source", "test"} {
		list := group[kind]
		if j := slices.IndexFunc(list, func(c candidate) bool { return c.f.name == name }); j >= 0 {
			return list, j
		}
	}
	return nil, -1
}

// Center one chain of excerpts on the uses of the intermediate
// declarations. Keep the text match when a name cannot be followed.
func traceTest(group map[string][]candidate, route []string, launch func(string, string) (int, bool)) {
	var symbol string
	next := 0
	for i, name := range slices.Backward(route) {
		list, j := routeCandidate(group, name)
		if j < 0 {
			return
		}
		c := &list[j]
		if c.kind == "changed" || c.calls > 0 {
			symbol = declarationNear(languageGroup(c.f.name), c.f.data, c.offset)
			continue
		}
		// A child process starts by filename and may have no common
		// symbols with its caller. Show the launch and nearby assertion.
		pos := -1
		if launch != nil && i+1 < len(route) {
			if off, ok := launch(name, route[i+1]); ok && off >= 0 && off < len(c.f.data) {
				pos = off
			}
		}
		if pos < 0 {
			pos, _ = useOffset(c.f.name, c.f.data, symbol)
		}
		if pos < 0 {
			symbol = ""
			continue
		}
		c.offset = pos
		symbol = declarationNear(languageGroup(c.f.name), c.f.data, pos)
		// Keep intermediate callers ahead of ordinary word
		// matches, after direct uses of changed functions.
		if c.kind == "source" && j >= next {
			for next < j && list[next].calls != 0 {
				next++
			}
			promote(list[next:], j-next)
			next++
		}
	}
}
