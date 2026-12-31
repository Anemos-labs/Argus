package review

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
)

const followupInstructions = `
Help the next independent reviewer check a real interaction. Think of one specific question that the supplied excerpts cannot answer. Which missing caller, definition, test, documentation or implementation in this repository would resolve it? Trace the next step even for a tiny diff. Avoid builtins and generic names. In the same JSON answer, request one useful missing piece in "need" with {"symbol":"exactIdentifier"} or {"path":"exact/repo/path","line":10}. Use a real identifier from the change or its supporting excerpts. Prefer the symbol when the file or line is unknown. If the definition was supplied already, request its callers with {"symbol":"exactIdentifier","find":"uses"}. Narrow a symbol request to "tests", "docs" or "definition" when that is the evidence missing. Omit find for general search. Never repeat supplied code. Omit need if the interaction is already clear. Complete your own assessment now using only the evidence already shown. Do not assume the missing code contains a bug.
`

// Point to unseen, host-selected locations. Never pass a selector's
// suggestions to a reader, repeat supplied code or count hints as evidence.
func (job *batchPass) followupPrompt() string {
	s := &job.search
	if len(s.offered) == 0 {
		return followupInstructions
	}
	const header = "\nPossible next steps outside the PR (untrusted locations only, never evidence). Pick one for need if relevant, or request an identifier instead.\n"
	var hints strings.Builder
	count := 0
	for _, v := range s.suggestions {
		q := v.Lookup()
		if !slices.Contains(s.offered, q) || slices.Contains(s.requested, q) || slices.ContainsFunc(s.added, func(span briefing.Span) bool {
			return span.Path == v.Path && span.Revision == "" && span.Start <= v.Line && v.Line <= span.End
		}) {
			continue
		}
		row, err := json.Marshal(q)
		if err != nil || len(header)+hints.Len()+len(v.Kind)+len(row)+2 > 1120 {
			continue
		}
		hints.WriteString(v.Kind + " " + string(row) + "\n")
		count++
		if count == 6 {
			break
		}
	}
	if count == 0 {
		return followupInstructions
	}
	return followupInstructions + header + hints.String()
}

// A request is part of an existing reader response. It never triggers a
// new model call, changes the revision, or takes space from the original
// selection. A pass without the original search gets no follow-up search.
func (cfg Config) allowFollowup(job *batchPass) bool {
	r := cfg.live
	s := &job.search
	return !cfg.replayDiffOnly && s.planned && r != nil && r.library != nil &&
		r.canSupport(job.diff) && job.room() >= 768 && len(s.prior)+len(s.added) < maxPanelRecords
}

// A first round has at most four readers. Search in host slot order,
// deduplicate across both rounds and keep the query out of the report.
func (r *reviewContext) followup(ctx context.Context, job *batchPass, valid map[string]string) error {
	var fresh []briefing.Lookup
	repeated := 0
	for _, id := range slices.Sorted(maps.Keys(valid)) {
		var ask struct {
			Need json.RawMessage `json:"need"`
		}
		if json.Unmarshal([]byte(answerBody(valid[id])), &ask) != nil || len(ask.Need) == 0 {
			continue
		}
		q, ok := validLookup(ask.Need)
		if !ok {
			continue
		}
		if slices.Contains(job.search.requested, q) || slices.Contains(fresh, q) {
			repeated++
		} else {
			fresh = append(fresh, q)
		}
		if len(fresh)+repeated == briefing.MaxLookups {
			break
		}
	}
	n := len(fresh) + repeated
	if n == 0 && job.search.spare.Context == "" {
		return nil
	}
	s := &job.search
	pack, counts, err := r.library.Resolve(ctx, fresh, briefing.LookupScope{
		Prior: slices.Concat(s.prior, s.added), Nearby: s.nearby, Bytes: job.room(),
	})
	if err != nil {
		return err
	}
	counts.Repeated += repeated
	r.counts.recordLookups(n, counts)
	r.counts.recordLocations(s.offered, fresh, pack.Spans)
	r.counts.ReaderLookups += n
	r.counts.ReaderMatches += counts.Matched
	// Spend unused room on automatic evidence that didn't fit in the
	// first round. A returned excerpt is never itself a search hit.
	requested := len(pack.Spans)
	if s.spare.Context != "" {
		records := maxPanelRecords - len(s.prior) - len(s.added)
		fillMissing(&pack, s.spare, records, job.room(), records, s.added...)
	}
	if len(pack.Spans) > 0 {
		// The first readers cannot cite evidence they did not receive.
		s.before = make(map[string]int, len(job.workers))
		for id := range job.workers {
			s.before[id] = len(s.added)
		}
		r.attach(job, pack, requested)
	}
	return nil
}
