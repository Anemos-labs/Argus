package codemap

import (
	"cmp"
	"context"
	"slices"

	"github.com/anemos-labs/argus/internal/briefing"
)

// ScanReport describes a single saved baseline. All integers in Callers,
// Members, Route and Copies refer to positions in Files, sorted by path.
// This keeps a large fan-in cheap to transmit. Never expose Git blob IDs,
// symbols, source text or excluded paths to the caller.
type ScanReport struct {
	// Populated only by ScanRevisions for the local context preview.
	ReviewLinks ReviewLinks `json:"-"`

	Base           string          `json:"base"`
	Indexed        int             `json:"indexed"`
	Excluded       int             `json:"excluded"`
	Skipped        int             `json:"skipped"`
	Partial        bool            `json:"partial"`
	Unresolved     int             `json:"unresolved"`
	Tentative      int             `json:"tentative"`
	ParseGaps      int             `json:"parseGaps"`
	Links          int             `json:"links"`
	Tests          int             `json:"tests"`
	Files          []ScanFile      `json:"files"`
	Cycles         []ScanCycle     `json:"cycles"`
	Copies         [][]int         `json:"copies"`
	Patterns       *ChangePatterns `json:"patterns,omitempty"`
	Changes        *ScanChanges    `json:"changes,omitempty"`
	TestPriorities []int           `json:"testPriorities,omitempty"` // indices into Files
}

// Consumers counts direct dependents other than tests. TestDistance is the
// shortest number of static links from any test. Zero means a test itself or
// no known link. Neither reachability nor its absence establishes coverage.
type ScanFile struct {
	// Only populated in memory by ScanRevisions for local coverage.
	SourceLines  int    `json:"-"`
	GoFile       string `json:"-"`
	Path         string `json:"path"`
	Bytes        int    `json:"bytes"`
	Test         bool   `json:"test,omitempty"`
	Callers      []int  `json:"callers,omitempty"`
	Consumers    int    `json:"consumers"`
	Dependencies int    `json:"dependencies"`
	TestDistance int    `json:"testDistance,omitempty"`
	// TestViaEmbed is true only when every mapped route from a test
	// depends on packaging a file with //go:embed.
	TestViaEmbed bool `json:"testViaEmbed,omitempty"`
	RecentEdits  int  `json:"recentEdits,omitempty"` // at least three edits in the sampled history
}

// Each cycle group is a maximal strongly connected component of non-test
// imports. Route shows one concrete loop through its first member.
type ScanCycle struct {
	Members []int `json:"members"`
	Route   []int `json:"route"`
}

// Exclude small, often intentional, copies such as package markers.
const minCopySize = 256

// Scan reads one intact, repository-scoped baseline without opening the
// checkout or contacting a provider. Omit excluded paths before following
// any links, including links through an excluded intermediary.
func Scan(ctx context.Context, req Request, exclude func(string) bool) (ScanReport, error) {
	if err := ctx.Err(); err != nil {
		return ScanReport{}, err
	}
	if req.RepositoryID <= 0 || req.Head != "" || req.MergeBase != "" || req.Rebuild || req.SupportingInputs {
		return ScanReport{}, ErrNoMap
	}
	base, err := readBaseline(ctx, req, loadSnapshot)
	if err != nil {
		return ScanReport{}, err
	}
	// An extra filter changes the graph and its numbering. Never reuse a
	// comparison for a narrower view or a different project's settings.
	saved := req.SavedScan
	compare := saved != nil && exclude == nil && saved.Key != "" && saved.Key == base.ScanKey && base.parser == parserRevision
	if saved != nil && saved.Exclude != nil {
		extra := exclude
		exclude = func(name string) bool { return saved.Exclude(name) || extra != nil && extra(name) }
	}
	report, err := scanSnapshot(ctx, base, exclude)
	if err != nil {
		return ScanReport{}, err
	}
	report.TestPriorities = TestPriorities(report.Files, nil)
	if compare && base.Changes.valid(report) {
		report.Changes = &base.Changes.ScanChanges
	}
	return report, nil
}

// FilteredSource reports whether the built-in source path rules would
// exclude an otherwise supported file. Callers supply an already-known
// changed path. No scan or access to the file is required.
func FilteredSource(p string) bool {
	return scanSource(p) && !briefing.SourceCandidate(p)
}

func scanSource(p string) bool {
	lang := language(p)
	return lang != "" && parserKind(p) == lang
}

func scanSnapshot(ctx context.Context, base *snapshot, exclude func(string) bool) (ScanReport, error) {
	return scanGraph(ctx, base, scanSelection{exclude: exclude}, false)
}

// A comparison uses one set of path rules for both revisions. Check each
// distinct name once. File contents, roles and links still belong to their
// own revision. The memo never crosses a request or a filter change.
type scanSelection struct {
	exclude func(string) bool
	memo    map[string]bool
}

func (s scanSelection) allows(p string) bool {
	if allowed, ok := s.memo[p]; ok {
		return allowed
	}
	allowed := scanSource(p) && briefing.SourceCandidate(p) && (s.exclude == nil || !s.exclude(p))
	if s.memo != nil {
		s.memo[p] = allowed
	}
	return allowed
}

// Live reviews only need test reachability. Resolve eligibility, direct
// links and shortest paths once here for both uses. Skip unrelated scans
// for copies, co-edits and import loops on the review path.
func scanGraph(ctx context.Context, base *snapshot, selection scanSelection, linksOnly bool) (ScanReport, error) {
	g := base.resolved
	out := ScanReport{
		Base: base.Base, Indexed: len(g.paths), Skipped: base.Skipped,
		Partial: g.partial || base.Skipped > 0, Unresolved: g.unresolved,
		Files: make([]ScanFile, 0, len(g.paths)), Cycles: []ScanCycle{}, Copies: [][]int{},
	}
	index := make(map[string]int, len(g.paths))
	copies := map[string][]int{}
	var tests []int
	for _, p := range g.paths {
		if err := ctx.Err(); err != nil {
			return ScanReport{}, err
		}
		f := base.Files[p]
		if !selection.allows(p) {
			out.Excluded++
			continue
		}
		i := len(out.Files)
		index[p] = i
		if f.Partial {
			out.ParseGaps++
			out.Partial = true
		}
		test := candidateTest(p, f)
		out.Files = append(out.Files, ScanFile{Path: p, Bytes: f.Size, Test: test})
		if test {
			tests = append(tests, i)
		} else if !linksOnly && f.Size >= minCopySize {
			copies[f.OID] = append(copies[f.OID], i)
		}
	}
	out.Tests = len(tests)
	if !linksOnly {
		out.Patterns = base.Recent.scanPatterns(g.paths, index, out.Files)
	}
	for _, group := range copies {
		if len(group) > 1 {
			out.Copies = append(out.Copies, group)
		}
	}
	slices.SortFunc(out.Copies, func(a, b []int) int {
		// Largest repeated byte totals first. Index ties follow path order.
		size := func(group []int) int64 { return int64(len(group)-1) * int64(out.Files[group[0]].Bytes) }
		return cmp.Or(cmp.Compare(size(b), size(a)), cmp.Compare(a[0], b[0]))
	})

	type edge struct {
		to    int
		embed bool
	}
	deps := make([][]edge, len(out.Files))
	hasEmbeds := false
	var imports [][]int
	if !linksOnly {
		imports = make([][]int, len(out.Files))
	}
	for _, l := range g.links {
		if err := ctx.Err(); err != nil {
			return ScanReport{}, err
		}
		from, ok := index[l.From]
		to, found := index[l.To]
		if !ok || !found {
			continue
		}
		if l.Kind == "candidate" {
			out.Tentative++
		}
		if !directLink(l) {
			continue
		}
		deps[from] = append(deps[from], edge{to, l.Kind == "embeds"})
		hasEmbeds = hasEmbeds || l.Kind == "embeds"
		out.Links++
		out.Files[from].Dependencies++
		target := &out.Files[to]
		target.Callers = append(target.Callers, from)
		if !out.Files[from].Test {
			target.Consumers++
			if !linksOnly && l.Kind == "imports" && !target.Test {
				imports[from] = append(imports[from], to)
			}
		}
	}

	// One multi-source breadth-first walk gives every file's nearest
	// potential test, even beyond the console's default planning depth.
	for i := 0; i < len(tests); i++ {
		if err := ctx.Err(); err != nil {
			return ScanReport{}, err
		}
		from := tests[i]
		for _, link := range deps[from] {
			f := &out.Files[link.to]
			if !f.Test && f.TestDistance == 0 {
				f.TestDistance = out.Files[from].TestDistance + 1
				tests = append(tests, link.to)
			}
		}
	}
	if hasEmbeds {
		// Preserve shortest distances for navigation. Walk again without
		// packaging edges, including longer alternatives and cycles. Reuse
		// the first queue, which already lists every reachable non-test.
		for _, i := range tests[out.Tests:] {
			out.Files[i].TestViaEmbed = true
		}
		tests = tests[:out.Tests]
		for i := 0; i < len(tests); i++ {
			if err := ctx.Err(); err != nil {
				return ScanReport{}, err
			}
			for _, link := range deps[tests[i]] {
				if !link.embed && out.Files[link.to].TestViaEmbed {
					out.Files[link.to].TestViaEmbed = false
					tests = append(tests, link.to)
				}
			}
		}
	}
	if !linksOnly {
		out.Cycles = scanCycles(ctx, imports)
	}
	if err := ctx.Err(); err != nil {
		return ScanReport{}, err
	}
	return out, nil
}
