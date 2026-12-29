package codemap

import (
	"context"
	"strings"
)

const (
	maxMatches   = 24
	maxNeighbors = 64
)

type Neighborhood struct {
	Base      string   `json:"base"`
	Focus     string   `json:"focus"`
	Matches   []string `json:"matches"`
	Total     int      `json:"total"`
	Incoming  []Link   `json:"incoming"`
	Outgoing  []Link   `json:"outgoing"`
	Partial   bool     `json:"partial"`
	Truncated bool     `json:"truncated"`
}

func neighborhood(ctx context.Context, base *snapshot, g graph, query string) (Neighborhood, error) {
	result := Neighborhood{Base: base.Base, Matches: []string{}, Incoming: []Link{}, Outgoing: []Link{}, Partial: base.Skipped > 0}
	result.Partial = result.Partial || g.partial
	addMatch := func(p string) {
		result.Total++
		if len(result.Matches) < maxMatches {
			result.Matches = append(result.Matches, p)
		} else {
			result.Truncated = true
		}
	}
	if base.Files[query] != nil {
		addMatch(query)
	}
	needle := strings.ToLower(query)
	for _, p := range g.paths {
		result.Partial = result.Partial || base.Files[p].Partial
		if p != query && strings.Contains(strings.ToLower(p), needle) {
			addMatch(p)
		}
	}
	result.Truncated = result.Truncated || result.Partial
	if result.Total == 0 {
		return result, ctx.Err()
	}
	result.Focus = result.Matches[0]
	appendBounded := func(dst *[]Link, l Link) {
		if len(*dst) >= maxNeighbors {
			result.Truncated = true
			return
		}
		*dst = append(*dst, l)
	}
	for _, l := range g.links {
		if l.From == result.Focus {
			appendBounded(&result.Outgoing, l)
		}
		if l.To == result.Focus {
			appendBounded(&result.Incoming, l)
		}
	}
	return result, ctx.Err()
}
