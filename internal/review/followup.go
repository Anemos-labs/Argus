package review

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/anemos-labs/argus/internal/briefing"
)

const followupInstructions = `
If a specific piece of missing code could settle a question, you may also include one "need" field in your JSON answer. Ask for a missing caller, helper, test or definition with {"symbol":"exactIdentifier"} or {"path":"exact/repo/path","line":10}. Choose a real name from the change. Do not repeat evidence already shown. Omit need if nothing is missing. Finish your own assessment using only supplied evidence. The host may retrieve the missing code for an independent check.
`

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
	if n == 0 {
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
	r.counts.ReaderLookups += n
	r.counts.ReaderMatches += counts.Matched
	if len(pack.Spans) > 0 {
		// The first readers cannot cite evidence they did not receive.
		s.before = make(map[string]int, len(job.workers))
		for id := range job.workers {
			s.before[id] = len(s.added)
		}
		r.attach(job, pack, len(pack.Spans))
	}
	return nil
}
