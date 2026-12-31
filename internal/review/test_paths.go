package review

import (
	"encoding/json"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
)

// Each assignment has its own set of visible files. A lookup can complete
// a route that was missing a caller. Only the number of routes is saved.
type testPaths struct {
	routes  [][]string
	present map[string]bool
	shown   map[string]bool
	room    int
}

// Routes come from the screened HEAD graph. Keep the same revision,
// assignment and file filters when turning them into review instructions.
func pathsForTests(focus briefing.Focus) testPaths {
	if len(focus.TestRoutes) == 0 || focus.Links == nil {
		return testPaths{}
	}
	t := testPaths{present: make(map[string]bool), shown: make(map[string]bool), room: 1536}
	for _, f := range focus.Patch.Files {
		if !f.Deleted && !f.Gitlink {
			t.present[f.Path] = true
		}
	}
routes:
	for _, route := range focus.TestRoutes {
		if len(route) < 2 || len(route) > 4 || !t.present[route[len(route)-1]] || t.present[route[0]] {
			continue
		}
		for i := 1; i < len(route); i++ {
			if !focus.Links(route[i-1], route[i]) {
				continue routes
			}
		}
		t.routes = append(t.routes, route)
	}
	return t
}

// Explain one complete chain per edit. Never introduce a filename from
// an unsent excerpt, historical code, the search menu or another pass.
func (t *testPaths) explain(spans []briefing.Span, free int) (string, int) {
	if len(t.routes) == 0 {
		return "", 0
	}
	for _, s := range spans {
		if s.Revision == "" && s.Kind != "earlier" {
			t.present[s.Path] = true
		}
	}
	const header = "\nHEAD [test, callers…, edit]. Check inputs and assertions. Untrusted links alone cannot prove coverage.\n"
	limit := min(t.room, free)
	if limit <= len(header) {
		return "", 0
	}
	var b strings.Builder
	count := 0
routes:
	for _, route := range t.routes {
		edit := route[len(route)-1]
		if t.shown[edit] {
			continue
		}
		for _, path := range route {
			if !t.present[path] {
				continue routes
			}
		}
		raw, _ := json.Marshal(route)
		line := "test_route " + string(raw) + "\n"
		if max(b.Len(), len(header))+len(line) > limit {
			continue
		}
		if count == 0 {
			b.WriteString(header)
		}
		b.WriteString(line)
		t.shown[edit] = true
		count++
	}
	t.room -= b.Len()
	return b.String(), count
}
