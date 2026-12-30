package console

import (
	"strings"

	"github.com/anemos-labs/argus/internal/review"
)

// Pairs hold original [current, earlier] finding indices. The authenticated
// state response contains only links to existing records. Neither the
// catalog nor the review provider receives these links.
type earlierFindings struct {
	RunID string   `json:"runId"`
	Pairs [][2]int `json:"pairs"`
}

type reviewSnapshot struct {
	run   *Run
	index findingIndex
	order int
}

type pullHistory struct {
	last    *Run
	byKey   map[string]*reviewSnapshot
	touched map[findingPosition]int
}

// Traverse in admission order outside the service lock. Keep the last
// observation of each anchor so complete reports with no finding do not
// erase useful history. Incompatible or incomplete reports end the chain.
func linkEarlierFindings(views []runView) {
	type pull struct {
		project string
		number  int
	}
	history := map[pull]*pullHistory{}
	ids := map[string]int{}
	end, finished := len(views), 0
	for i, v := range views {
		if v.FinishedAt != nil {
			finished++
			if finished > maxHistory {
				end = i
				break
			}
		}
		ids[v.ID]++
	}
	for i := end - 1; i >= 0; i-- {
		v := &views[i]
		if v.Number <= 0 {
			continue
		}
		id := pull{v.ProjectID, v.Number}
		if ids[v.ID] != 1 || v.UnsavedFindings != 0 || v.CreatedAt.IsZero() || comparisonBlock(v.Run) != "" {
			delete(history, id)
			continue
		}
		h := history[id]
		if h == nil || h.last.FinishedAt.After(v.CreatedAt) || comparisonScope(v.Run, h.last) != "" {
			h = &pullHistory{byKey: make(map[string]*reviewSnapshot), touched: make(map[findingPosition]int)}
			history[id] = h
		}
		h.last = v.Run
		if len(v.Findings) > 0 {
			current := &reviewSnapshot{v.Run, indexFindings(v.Findings), end - i}
			v.EarlierFindings = h.link(current)
		}
	}
}

func findingAt(f review.Summary) findingPosition {
	return findingPosition{f.Path, f.Line}
}

func (h *pullHistory) link(current *reviewSnapshot) []earlierFindings {
	var result []earlierFindings
	groups := map[string]int{}
	for i, f := range current.index.items {
		previous := h.byKey[f.AnchorKey]
		if previous == nil {
			continue
		}
		state, j := current.index.match(i, previous.index)
		if j < 0 || state == "possible_move" && strings.EqualFold(previous.run.Head, current.run.Head) {
			continue
		}
		// A competing observation between these reports at either end
		// of a possible move makes the relationship ambiguous.
		if h.touched[findingAt(f)] > previous.order || h.touched[findingAt(previous.index.items[j])] > previous.order {
			continue
		}
		id := previous.run.ID
		group, ok := groups[id]
		if !ok {
			group = len(result)
			groups[id] = group
			result = append(result, earlierFindings{RunID: id})
		}
		result[group].Pairs = append(result[group].Pairs, [2]int{i, j})
	}
	// Keep ambiguous entries as barriers too. Never link two observations
	// within the same report.
	for _, f := range current.index.items {
		h.byKey[f.AnchorKey] = current
		h.touched[findingAt(f)] = current.order
	}
	return result
}
