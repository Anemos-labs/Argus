package review

import (
	"context"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
)

const (
	shiftLocationLimit = 4096
	shiftAnchorLimit   = 100
)

// Follow surviving lines only in the Git objects already in this checkout.
// Spend at most a second of the existing discussion deadline before GitHub
// checks the earlier PRs. Missing history must not erase a direct match.
func (x *editHistory) followShifts(ctx context.Context, src, base string, allowed map[string]bool) {
	if x.locations == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	type candidates struct {
		head       string
		points     []changes.Position
		byPosition map[changes.Position][]*replacement
	}
	groups := make(map[string]*candidates)
	var order []*candidates
	remaining := shiftAnchorLimit
	for _, e := range x.order {
		path, head := e.anchor.Path, e.review.Head
		if e.baseLine != 0 || head == base || !allowed[path] || len(x.edits[path]) == 0 {
			continue
		}
		group := groups[head]
		if remaining == 0 || group == nil && len(order) >= priorPullLimit {
			x.shiftLimited = true
			continue
		}
		if group == nil {
			group = &candidates{head: head, byPosition: make(map[changes.Position][]*replacement)}
			groups[head] = group
			order = append(order, group)
		}
		pos := changes.Position{Path: path, Line: e.anchor.Line}
		if group.byPosition[pos] == nil {
			group.points = append(group.points, pos)
		}
		group.byPosition[pos] = append(group.byPosition[pos], e)
		remaining--
	}
	for _, group := range order {
		pending := map[*replacement]int{}
		err := changes.FollowShifts(ctx, src, group.head, base, group.points, func(was, now changes.Position, line string) {
			if x.edits[now.Path][now.Line][0] == 0 || !usableFindingLine(line) {
				return
			}
			for _, e := range group.byPosition[was] {
				if x.matches(e, line) {
					pending[e] = now.Line
				}
			}
		})
		if err != nil {
			x.shiftLimited = true
			continue
		}
		for e, line := range pending {
			e.baseLine = line
			e.span = x.edits[e.anchor.Path][line]
		}
	}
}
