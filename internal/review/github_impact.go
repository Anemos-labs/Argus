package review

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Built only for an ordinary PR. Never serialize supporting paths, source,
// replies or graph data. A location points to an edit, not to a call site.
type reviewBrief struct {
	check     *SuggestedCheck
	checkAt   Cite
	tests     *TestFocus
	localGaps bool
	threads   walkthroughThreads
	head      string
	locations *LocationChanges
	routes    []impactRoute
	outside   ContextFiles
	citations *ContextCitations
	since     *ReviewUpdate
}

type impactRoute struct {
	edits   []Cite
	test    bool
	outside int // number of unnamed supporting files before the edit
}

const maxImpactRoutes = 3

// Point at the highest-ranked finding in each file, then an edit that a
// reviewer checked against an outside excerpt. An earlier import is often
// a poor starting point. Keep only the line number, including across passes
// that cover separate hunks of the same file.
func impactLines(locations map[string]Cite, changes []Change, items []Finding, cited citations) map[string]int {
	ranges := make(map[string][][2]int, len(locations))
	for _, edit := range changes {
		if locations[edit.File].File != "" {
			ranges[edit.File] = append(ranges[edit.File], edit.Lines...)
		}
	}
	priority := make(map[string]int)
	prefer := func(file string, line, rank int) {
		at, ok := locations[file]
		if !ok || line < 1 || line >= 1<<30 || rank < priority[file] ||
			rank == priority[file] && line >= at.Line {
			return
		}
		if slices.ContainsFunc(ranges[file], func(r [2]int) bool { return r[0] <= line && line <= r[1] }) {
			at.Line = line
			locations[file] = at
			priority[file] = rank
		}
	}
	for i, f := range items {
		at := f.at()
		prefer(at.File, at.Line, len(items)-i+1)
	}
	for at := range cited.locations {
		prefer(at.Path, at.Line, 1)
	}
	return priority
}

// Only counts of distinct files outside the diff may leave this function.
// An excerpt is evidence supplied to a review, never a test execution.
func extraSources(files ContextFiles, cited *ContextCitations) string {
	var parts []string
	for _, group := range []struct {
		n         int
		one, many string
	}{
		{files.Source, "source file", "source files"},
		{files.Tests, "test file", "test files"},
		{files.Docs, "document", "documents"},
	} {
		if group.n < 0 || group.n > 1_000_000 {
			return ""
		}
		if group.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", group.n, plural(group.n, group.one, group.many)))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	summary := "**Excerpts from outside the diff** · " + strings.Join(parts, " · ") + "\n\n"
	if cited == nil || cited.Edits < 1 || cited.Edits > 1_000_000 ||
		cited.Source < 0 || cited.Source > files.Source ||
		cited.Tests < 0 || cited.Tests > files.Tests ||
		cited.Docs < 0 || cited.Docs > files.Docs {
		return summary
	}
	n := cited.Source + cited.Tests + cited.Docs
	if n > 0 {
		summary += fmt.Sprintf("Reviewers cited %d of %d outside %s in predictions about %d edited %s. Argus checked the references without running tests.\n\n",
			n, files.Outside(), plural(files.Outside(), "file", "files"), cited.Edits, plural(cited.Edits, "line", "lines"))
	}
	return summary
}

func (r *reviewContext) prepareBrief(report *Report, out *Outcome) {
	if out.Restricted || report.Commit != out.Head || r == nil || r.head == "" || r.head != out.Head || r.library == nil {
		return
	}
	brief := &report.brief
	brief.head = r.head
	brief.localGaps = out.Coverage.localGaps()
	brief.tests = nil
	if out.Coverage != nil && out.TestFocus.valid(out.Base, report.Commit, out.Coverage.Verified) {
		// Ordinary walkthroughs compare from the PR fork point.
		focus := *out.TestFocus
		focus.Base = report.Base
		brief.tests = &focus
	}
	brief.outside = r.files.counts
	brief.citations = r.cited.snapshot(r.files)
	if s := out.SinceReview; s != nil {
		brief.since = &ReviewUpdate{From: s.From, Files: s.Files, Changed: s.Changed, Dropped: s.Dropped}
	}
	// Only a complete review can establish that each displayed edit was
	// eligible. The ordinary findings keep their own citation rules.
	if !complete(report) || out.Coverage == nil || out.Coverage.Paths != out.Coverage.Verified {
		return
	}

	// Use only admitted changes with an actual HEAD line. In particular never
	// derive a label from a mixed-revision impact sample or a model response.
	locations := map[string]Cite{}
	var roots []string
	for _, edit := range report.Changes {
		name := edit.File
		if len(edit.Lines) == 0 || locations[name].File != "" || r.excluded[name] || !r.library.Contains(name) ||
			len(name) > 120 || !reportFieldOK(name) || strings.ContainsAny(name, "[]>") {
			continue
		}
		at := Cite{File: name, Line: edit.Lines[0][0]}
		if !validCite(at) {
			continue
		}
		locations[name] = at
		if !r.links.IsTest(r.head, name) {
			roots = append(roots, name)
		}
	}
	if len(locations) == 0 {
		return
	}
	eligible := func(name string) bool { return locations[name].File != "" }
	items, _ := report.actionable()
	priority := impactLines(locations, report.Changes, items, r.cited)
	slices.SortFunc(roots, func(a, b string) int { return cmp.Or(cmp.Compare(priority[b], priority[a]), strings.Compare(a, b)) })
	candidates := r.links.Routes(r.head, roots, eligible)
	// The impact map also has edges from the old version. Use only the
	// separate edit index, and require each edge to still exist on HEAD.
	for _, edge := range out.Map.EditLinks() {
		if eligible(edge.From) && eligible(edge.To) && r.links.Links(r.head, edge.From, edge.To) {
			candidates = append(candidates, []string{edge.From, edge.To})
		}
	}
	// Prefer a test reaching the most important finding. A longer route
	// shows an intermediate consumer that two unrelated pairs wouldn't.
	score := func(route []string) int {
		value := len(route)
		if r.links.IsTest(r.head, route[0]) {
			value += 8
		}
		p := 0
		for _, name := range route {
			p = max(p, priority[name])
		}
		return value + 16*p
	}
	slices.SortFunc(candidates, func(a, b []string) int { return cmp.Or(cmp.Compare(score(b), score(a)), slices.Compare(a, b)) })
	seen := map[[2]string]bool{}
	for _, row := range candidates {
		fresh := false
		for i := 1; i < len(row); i++ {
			if !seen[[2]string{row[i-1], row[i]}] {
				fresh = true
			}
		}
		if !fresh {
			continue
		}
		route := impactRoute{test: r.links.IsTest(r.head, row[0])}
		for i, name := range row {
			if i > 0 {
				seen[[2]string{row[i-1], name}] = true
			}
			route.edits = append(route.edits, locations[name])
		}
		brief.routes = append(brief.routes, route)
		if len(brief.routes) == maxImpactRoutes {
			break
		}
	}
	if len(brief.routes) == 0 {
		// For a single edit, a test may reach the changed file through
		// callers elsewhere. Require each supporting file to have supplied
		// an excerpt. Keep only the distance and the in-PR endpoint.
		included := func(name string) bool {
			item := r.files.paths[name]
			return eligible(name) || !item.edited && item.kind != "" && r.library.Contains(name)
		}
		for _, route := range r.links.Routes(r.head, roots, included) {
			before := route[:len(route)-1]
			if slices.ContainsFunc(before, eligible) {
				continue
			}
			target := locations[route[len(route)-1]]
			brief.routes = []impactRoute{{test: true, outside: len(before), edits: []Cite{target}}}
			break
		}
	}
}

// Keep the visible text useful on GitHub mobile and in plain Markdown
// readers. Permalinks always refer to the exact commit being discussed.
func (r reviewBrief) impact(repo, head string) string {
	if r.head != head || len(r.routes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("### Where to test\n\n")
	for _, route := range r.routes {
		var labels []string
		if route.outside > 0 {
			labels = append(labels, "Test outside this PR")
			if route.outside > 1 {
				n := route.outside - 1
				labels = append(labels, fmt.Sprintf("%d other %s", n, plural(n, "file", "files")))
			}
		}
		for _, edit := range route.edits {
			text, ok := renderedLocation(repo, head, edit)
			if !ok {
				return ""
			}
			labels = append(labels, text)
		}
		if route.test {
			b.WriteString("- **Test path** ")
		} else {
			b.WriteString("- **Dependency** ")
		}
		b.WriteString(strings.Join(labels, " → ") + "\n")
	}
	b.WriteString("\nArrows show file references. Links open the edits. Argus didn’t run tests.\n\n")
	b.WriteString(r.diagram())
	return b.String()
}

// GitHub renders Mermaid in a sandbox of its own. Never turn a path into
// syntax, an identifier, a URL or markup. Leave ambiguous labels out.
var graphLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,33}$`)

func (r reviewBrief) diagram() string {
	ids := map[string]int{}
	labels := map[string]string{}
	seen := map[[2]int]bool{}
	var b strings.Builder
	for _, route := range r.routes {
		prev := 0
		for _, edit := range route.edits {
			name := edit.File
			id := ids[name]
			if id == 0 {
				label := path.Base(name)
				if !graphLabel.MatchString(label) || labels[label] != "" {
					return ""
				}
				labels[label] = name
				id = len(ids) + 1
				ids[name] = id
				fmt.Fprintf(&b, "    n%d[\"%s\"]\n", id, label)
			}
			if prev > 0 && !seen[[2]int{prev, id}] {
				seen[[2]int{prev, id}] = true
				fmt.Fprintf(&b, "    n%d --> n%d\n", prev, id)
			}
			prev = id
		}
	}
	if len(ids) < 3 || len(ids) > 7 {
		return ""
	}
	return "<details>\n<summary>View dependency diagram</summary>\n\n```mermaid\nflowchart TD\n" + b.String() + "```\n\n</details>\n\n"
}
