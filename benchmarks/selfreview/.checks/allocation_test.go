package review

import (
	"fmt"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/harness"
)

func TestExamples(t *testing.T) {
	var o oracle
	defer o.finish()
	// Assign workers in turn rather than computing cumulative boundaries.
	for team := 8; team <= 32; team++ {
		for size := 1; size <= 8; size++ {
			roster := make([]string, size)
			counts := make([]int, size)
			for i := range roster {
				roster[i] = fmt.Sprintf("model-%d", i)
			}
			for worker := range team {
				counts[worker%size]++
			}
			var out Outcome
			out.recordTeams(Config{Team: team, Models: roster}, harness.Stats{}, nil)
			got := make([]int, len(out.Teams))
			for i, g := range out.Teams {
				if g.Model != roster[i] {
					t.Fatal("roster was reordered")
				}
				got[i] = g.Requested
			}
			reversed := slices.Clone(counts)
			slices.Reverse(reversed)
			o.compare(t, fmt.Sprintf("team %d across %d models", team, size), got, counts, reversed)
		}
		var solo Outcome
		solo.recordTeams(Config{Team: team}, harness.Stats{}, nil)
		o.compare(t, "default model", solo.Teams[0].Requested, team, team)
	}
	for _, args := range [][3]int{{8, 0, 0}, {8, 2, 2}, {8, 2, -1}, {0, 2, 0}} {
		o.compare(t, "invalid index or size", harness.GroupSize(args[0], args[1], args[2]), 0, 0)
	}
}
