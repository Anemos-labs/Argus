package review

import (
	"strconv"
	"strings"

	"github.com/anemos-labs/argus/internal/harness"
)

// ballotCounts carries only fixed numeric diagnostics. An answer that fails
// more than one rule is charged to its first failure exactly once.
type ballotCounts struct {
	Missing    int `json:"missing"`
	Malformed  int `json:"malformed"`
	Unanchored int `json:"unanchored"`
	Incomplete int `json:"incomplete"`
	Valid      int `json:"valid"`
}

// qualifiedBatch filters independent workers before synthesis. Each quota
// returned is the actual number of valid workers from that model. Keep their
// original identities so a lead cannot supply extra corroborating votes.
// A lead can check a group as soon as any one file reaches quorum.
// assemble still requires full independent coverage for each credited file.
func qualifiedBatch(cfg Config, job batchPass) (valid map[string]string, quotas []int, counts ballotCounts, ok bool) {
	valid = make(map[string]string, len(job.workers))
	quotas = make([]int, len(cfg.Models))
	if len(quotas) == 0 || len(job.quotas) != len(quotas) || harness.ValidateModels(cfg.Models) != nil {
		return
	}
	remaining := make([]int, len(quotas))
	copy(remaining, job.quotas)
	readers := make(map[string]int, len(job.diff.Files))
	for _, file := range job.diff.Files {
		readers[file.Path] = 0
	}
	ok = len(readers) > 0 && !job.diff.Partial && !job.diff.Truncated
	mostReaders := 0
	for id, raw := range job.workers {
		// These are Argus-assigned slot IDs. A model's offsets may span
		// multiple passes, so they need not start at zero in this pass.
		model, worker, found := strings.Cut(id, "/w")
		m, errM := strconv.Atoi(strings.TrimPrefix(model, "m"))
		w, errW := strconv.Atoi(worker)
		if !found || errM != nil || errW != nil || m < 1 || m > len(quotas) || w < 0 ||
			model != "m"+strconv.Itoa(m) || worker != strconv.Itoa(w) {
			counts.Malformed++
			ok = false
			continue
		}
		m--
		remaining[m]--
		if strings.TrimSpace(raw) == "" {
			counts.Missing++
			continue
		}
		vote, issue := decodeAnswerDetailed(raw)
		if issue == ballotCheckedEmpty {
			counts.Incomplete++
			continue
		}
		if issue != ballotOK {
			counts.Malformed++
			continue
		}
		// Apply the final report's quote requirements to the entire vote.
		// No checked paths from a discarded ballot may count toward quorum.
		anchored := true
		for _, finding := range vote.Findings {
			_, assigned := readers[finding.Path]
			if _, quoted := findingQuote(job.diff, finding.Path, finding.Line); !assigned || !quoted {
				anchored = false
				break
			}
		}
		if !anchored {
			counts.Unanchored++
			continue
		}
		checked := make(map[string]bool)
		for _, path := range vote.Checked {
			if _, assigned := readers[path]; assigned && !checked[path] {
				checked[path] = true
				readers[path]++
				mostReaders = max(mostReaders, readers[path])
			}
		}
		if len(checked) == 0 {
			counts.Incomplete++
			continue
		}
		quotas[m]++
		counts.Valid++
		valid[id] = raw
	}
	for m, n := range remaining {
		counts.Missing += max(n, 0)
		if n < 0 || quotas[m] == 0 {
			ok = false
		}
	}
	ok = ok && mostReaders >= quorum(cfg.Depth)
	return
}
