package review

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func (cfg Config) reportPath(p string) bool {
	return validCitePath(p) && !externalURL.MatchString(p) && !strings.ContainsAny(p, "<>") && !IsFixturePath(cfg.FixturePaths, p)
}

// ReviewSources measures what Argus assembled. Only aggregate counts are
// retained. An excerpt is neither proof of model attention nor coverage.
type ReviewSources struct {
	Citations *ContextCitations `json:"citations,omitempty"`
	Files     *ContextFiles     `json:"files,omitempty"`

	DiscussionEnabled     bool   `json:"discussionEnabled,omitempty"`
	Decisions             int    `json:"decisions,omitempty"`
	DiscussionUnavailable bool   `json:"discussionUnavailable,omitempty"`
	DiscussionLimited     bool   `json:"discussionLimited,omitempty"`
	MergedEnabled         bool   `json:"mergedEnabled,omitempty"`
	PriorPRsChecked       int    `json:"priorPRsChecked,omitempty"`
	PriorPRLimit          bool   `json:"priorPRLimit,omitempty"`
	MergedDecisions       int    `json:"mergedDecisions,omitempty"`
	ShiftedDecisions      int    `json:"shiftedDecisions,omitempty"`
	ShiftLimited          bool   `json:"shiftLimited,omitempty"`
	MergedUnavailable     bool   `json:"mergedUnavailable,omitempty"`
	EarlierEnabled        bool   `json:"earlierEnabled,omitempty"`
	Earlier               int    `json:"earlier,omitempty"`
	EarlierLimited        bool   `json:"earlierLimited,omitempty"`
	Searchable            int    `json:"searchable"`
	PartlySearchable      int    `json:"partlySearchable,omitempty"`
	OnDemand              int    `json:"onDemand,omitempty"`
	Oversized             int    `json:"oversized,omitempty"`
	MissingObjects        int    `json:"missingObjects,omitempty"`
	Limited               bool   `json:"limited,omitempty"`
	Changed               int    `json:"changed,omitempty"`
	Source                int    `json:"source,omitempty"`
	Tests                 int    `json:"tests,omitempty"`
	TestRoutes            int    `json:"testRoutes,omitempty"`
	Docs                  int    `json:"docs,omitempty"`
	Guidance              int    `json:"guidance,omitempty"`
	Together              int    `json:"together,omitempty"`
	Clipped               bool   `json:"clipped,omitempty"`
	SearchPlans           int    `json:"searchPlans,omitempty"`
	SuggestedLocations    int    `json:"suggestedLocations,omitempty"`
	ChosenLocations       int    `json:"chosenLocations,omitempty"`
	IncludedLocations     int    `json:"includedLocations,omitempty"`
	SearchIssue           string `json:"searchIssue,omitempty"`
	SearchUnavailable     int    `json:"searchUnavailable,omitempty"`
	Lookups               int    `json:"lookups,omitempty"`
	ReaderLookups         int    `json:"readerLookups,omitempty"`
	ReaderMatches         int    `json:"readerMatches,omitempty"`
	SkippedLookups        int    `json:"skippedLookups,omitempty"`
	Matched               int    `json:"matched,omitempty"`
	IncludedLookups       int    `json:"includedLookups,omitempty"`
	RepeatedLookups       int    `json:"repeatedLookups,omitempty"`
	UnavailableLookups    int    `json:"unavailableLookups,omitempty"`
	LimitedLookups        int    `json:"limitedLookups,omitempty"`
}

// Only fixed categories enter the report. Never retain a parser error or model text.
func (s *ReviewSources) searchFailure(issue string, n int) {
	if s.SearchUnavailable == 0 {
		s.SearchIssue = issue
	} else if s.SearchIssue != issue {
		s.SearchIssue = "mixed"
	}
	s.SearchUnavailable += n
}

type reviewContext struct {
	contracts map[string][]codemap.ContractEdit
	losses    *codemap.LostTestLinks
	updated   map[string]bool
	decisions []decisionHint
	included  map[int64]bool
	merged    map[int64]mergedContext
	earlier   *briefing.Earlier
	base      string
	notes     string
	priority  []string
	excluded  map[string]bool
	related   map[string][]changes.File
	library   *briefing.Library
	links     codemap.ReviewLinks
	head      string
	counts    ReviewSources
	files     contextTally
	cited     citations
}

func (r *reviewContext) scope(diff changes.Diff, passes []changes.Diff, links ...codemap.Link) {
	r.files = newContextTally(diff)
	r.related = relatedEdits(passes, links)
	// Start with every changed path excluded. Only fully admitted changes
	// may supply optional source, even for an entirely different pass.
	r.excluded = make(map[string]bool, len(diff.Files))
	for _, f := range diff.Files {
		r.excluded[f.Path] = true
	}
	for _, d := range passes {
		if !d.OmitExcerpts && len(d.Context) <= maxEvidenceDiff {
			for _, f := range d.Files {
				delete(r.excluded, f.Path)
				r.priority = append(r.priority, f.Path)
			}
		}
	}
	// The map precedes admission. Keep counts, but don't retain or
	// prioritize an example that crosses a withheld change.
	if r.losses != nil && len(r.excluded) > 0 {
		loss := *r.losses
		loss.Examples = nil
		omitted := func(p string) bool { return r.excluded[p] }
		for _, e := range r.losses.Examples {
			if !omitted(e.Path) && !slices.ContainsFunc(e.Route, omitted) {
				loss.Examples = append(loss.Examples, e)
			}
		}
		r.losses = &loss
	}
}

// An edit split into several assignments can have different restrictions
// in each one. Only pair whole, singly assigned changes with new HEAD text.
// Recheck both ends against the screened HEAD index when selecting lines.
func relatedEdits(passes []changes.Diff, links []codemap.Link) map[string][]changes.File {
	if len(passes) < 2 || len(links) == 0 {
		return nil
	}
	type edit struct {
		file changes.File
		pass int
	}
	byPath := make(map[string]edit)
	for i, d := range passes {
		for _, f := range d.Files {
			if _, seen := byPath[f.Path]; seen || d.OmitExcerpts || len(d.Context) > maxEvidenceDiff ||
				!f.Evidence || f.Gitlink || f.Deleted || len(f.Lines) == 0 {
				byPath[f.Path] = edit{pass: -1}
			} else {
				byPath[f.Path] = edit{file: f, pass: i}
			}
		}
	}
	out := make(map[string][]changes.File)
	for _, l := range links {
		a, okA := byPath[l.From]
		b, okB := byPath[l.To]
		if okA && okB && a.pass >= 0 && b.pass >= 0 && a.pass != b.pass {
			out[l.From] = append(out[l.From], b.file)
			out[l.To] = append(out[l.To], a.file)
		}
	}
	return out
}

func (r *reviewContext) open(ctx context.Context, src, head string, fixtures []string, m *codemap.Report) error {
	if r.library != nil {
		if head != r.head {
			return ErrEvidenceData
		}
		return ctx.Err()
	}
	priority := r.priority
	if r.losses != nil {
		for _, e := range r.losses.Examples {
			priority = append(priority, e.Path)
		}
	}
	if m != nil {
		priority = append(priority, m.TestPaths...)
		priority = append(priority, m.ImpactedPaths...)
		if m.Patterns != nil {
			for _, pair := range m.Patterns.Together {
				priority = append(priority, pair.Other.Path)
			}
		}
	}
	lib, err := briefing.OpenReviewLibrary(ctx, src, head, priority, func(name string) bool {
		return r.excluded[name] || IsFixturePath(fixtures, name)
	}, func(name string) bool {
		return r.files.paths != nil && !r.files.paths[name].edited
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrEvidenceData
	}
	r.library, r.head = lib, head
	r.counts.Searchable = lib.Len()
	r.counts.PartlySearchable = lib.Masked()
	r.counts.OnDemand, r.counts.Oversized = lib.OnDemand(), lib.Oversized()
	r.counts.MissingObjects = lib.Missing()
	r.counts.Limited = lib.Limited()
	return nil
}

// A removed context row must never be recovered from the same file by a
// different route. Independent callers and tests can still explain the
// visible operations. An unknown multiline ending keeps the pass diff-only.
func otherFilesOnly(d changes.Diff) bool {
	if !d.InventoryComplete || d.Partial || d.Truncated || len(d.Files) == 0 {
		return false
	}
	if len(d.Context) > maxEvidenceDiff {
		return (deletedPass(d) || d.WideChange()) && len(d.Context) <= changes.MaxExpandedBytes
	}
	return d.OmitExcerpts && !slices.ContainsFunc(d.Files, func(f changes.File) bool {
		return f.Redacted && !f.IsolatedRows
	})
}

// Check the admission ledger before opening the library and the actual
// index before selecting anything. Missing scope or a stale index can
// never expand an assignment's access.
func (r *reviewContext) canSupport(d changes.Diff) bool {
	if r == nil {
		return false
	}
	if !d.OmitExcerpts && len(d.Context) <= maxEvidenceDiff {
		return true
	}
	if !otherFilesOnly(d) {
		return false
	}
	for _, f := range d.Files {
		if !r.excluded[f.Path] || r.library != nil && r.library.Contains(f.Path) {
			return false
		}
	}
	return true
}

func (r *reviewContext) focus(d changes.Diff, m *codemap.Report, limit int) (briefing.Focus, string) {
	q := briefing.Focus{Patch: d, Changed: r.priority}
	if d.OmitExcerpts && r.library != nil && r.canSupport(d) {
		// Only the separate, screened HEAD selection gets this copy.
		// Earlier code, replies and retries keep the original restrictions.
		q.Patch.OmitExcerpts = false
	}
	// The map predates screening. For a partially visible change, search
	// from visible diff terms only. Never select from its original file,
	// unscreened links, historical text or prior discussions.
	if m == nil || slices.ContainsFunc(d.Files, func(f changes.File) bool { return f.Redacted }) {
		return q, ""
	}
	q.Tests = slices.Clone(m.TestPaths)
	assigned := make(map[string]bool, len(d.Files))
	paths := make([]string, 0, len(d.Files))
	for _, f := range d.Files {
		assigned[f.Path] = true
		paths = append(paths, f.Path)
		for _, other := range r.related[f.Path] {
			q.RelatedEdits = append(q.RelatedEdits, briefing.RelatedEdit{Assigned: f.Path, Other: other})
		}
	}
	// The sampled map below can contain references from the old revision.
	// For direct consumers use only the separate, exact HEAD index.
	if r.files.paths != nil {
		q.Consumers = make(map[string][]string)
		for _, to := range paths {
			if !r.library.Contains(to) || r.links.IsTest(r.head, to) {
				continue
			}
			for _, from := range r.links.Consumers(r.head, to) {
				if !r.files.paths[from].edited && r.library.Contains(from) {
					q.Consumers[from] = append(q.Consumers[from], to)
				}
			}
		}
	}
	q.TestRoutes = r.links.Routes(r.head, paths, r.library.Contains)
	q.LaunchOffset = func(from, to string) (int, bool) {
		if !r.library.Contains(from) || !r.library.Contains(to) {
			return 0, false
		}
		return r.links.LaunchOffset(r.head, from, to)
	}
	q.Links = func(from, to string) bool {
		return r.links.Links(r.head, from, to) && r.library.Contains(from) && r.library.Contains(to)
	}
	filtered := *m
	filtered.Patterns = nil
	if m.Patterns != nil {
		for _, pair := range m.Patterns.Together {
			p := pair.Other.Path
			if assigned[pair.File.Path] && !assigned[p] && r.library.Contains(p) {
				q.Together = append(q.Together, p)
				if pair.Other.Test {
					q.Tests = append(q.Tests, p)
				}
			}
		}
	}
	filtered.Links = nil
	for _, link := range m.Links {
		name := ""
		if assigned[link.From] {
			name = link.To
		} else if assigned[link.To] {
			name = link.From
		}
		if name == "" || !r.library.Contains(name) {
			continue
		}
		q.Neighbors = append(q.Neighbors, name)
		filtered.Links = append(filtered.Links, link)
	}
	q.LostTests = r.affectedByTestEdits(assigned)
	var note string
	if len(q.LostTests) > 0 {
		names, _ := json.Marshal(q.LostTests)
		hint := "Static test paths disappeared for these HEAD files. Check for replacement tests. A missing path alone cannot establish a defect or a coverage drop. Untrusted paths " + string(names) + "\n"
		if len(hint) <= limit/2 {
			note = hint
		}
	}
	return q, note + assignmentMap(filtered, d, limit-len(note))
}

// Use the old route only to associate an assigned edit with a current
// file. Never send the prior path, a previous test body or an unscreened
// file to the provider through this hint.
func (r *reviewContext) affectedByTestEdits(assigned map[string]bool) []string {
	if r.losses == nil {
		return nil
	}
	var paths []string
	for _, e := range r.losses.Examples {
		if !r.library.Contains(e.Path) {
			continue
		}
		related := assigned[e.Path]
		for _, step := range e.Route {
			related = related || assigned[step]
		}
		if related {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

func (r *reviewContext) record(s briefing.Selection, recurring []string, requested int) {
	r.files.add(s.Spans, requested)
	r.counts.Clipped = r.counts.Clipped || s.Limited
	for _, span := range s.Spans {
		if (span.Kind == "source" || span.Kind == "test") && slices.Contains(recurring, span.Path) {
			r.counts.Together++
		}
		switch span.Kind {
		case "earlier":
			r.counts.Earlier++
		case "changed":
			r.counts.Changed++
		case "source":
			r.counts.Source++
		case "test":
			r.counts.Tests++
		case "docs":
			r.counts.Docs++
		case "guidance":
			r.counts.Guidance++
		}
	}
}

// Publish a fresh value so an in-flight console snapshot remains immutable.
func (r *reviewContext) publish(out *Outcome) {
	if (r.library != nil || r.counts.DiscussionEnabled) && out != nil {
		counts := r.counts
		if r.library != nil {
			counts.Files = r.files.snapshot()
			counts.Citations = r.cited.snapshot(r.files)
		}
		out.Sources = &counts
	}
}
