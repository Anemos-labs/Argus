package localcheck

import (
	"cmp"

	"github.com/anemos-labs/argus/internal/codemap"
)

// Comparison describes two independently resolved scans. Report.Files
// always describes HEAD. Previous names never create new current rows.
type Comparison struct {
	Before       MapStats          `json:"before"`
	Moves        map[string]string `json:"moves,omitempty"`
	Earlier      []EarlierGroup    `json:"earlier,omitempty"`
	Lost         []string          `json:"lost,omitempty"`
	Gained       []string          `json:"gained,omitempty"`
	EarlierSteps map[string]string `json:"earlierSteps,omitempty"`
}

// EarlierGroup captures changed or missing membership. Current contains
// the indices of any overlapping checks of the same kind at HEAD. A prior
// group can split, or several groups may merge into one.
type EarlierGroup struct {
	Kind    string   `json:"kind"`
	Paths   []string `json:"paths"`
	Current []int    `json:"current,omitempty"`
}

func mapStats(s codemap.ScanReport) MapStats {
	return MapStats{Files: len(s.Files), Tests: s.Tests, Links: s.Links, Skipped: s.Skipped,
		Excluded: s.Excluded, Unresolved: s.Unresolved, Tentative: s.Tentative, Partial: s.Partial}
}

func testStep(files []codemap.ScanFile, f codemap.ScanFile) int {
	for _, i := range f.Callers {
		caller := files[i]
		if caller.Test == (f.TestDistance == 1) && caller.TestDistance == f.TestDistance-1 {
			return i
		}
	}
	return -1
}

// Keep only one step per prior dependency. Even if removing one test
// affects a chain of thousands of files, the evidence stays linear.
// Gained links can use the existing HEAD graph directly.
func compareTests(maps codemap.Revisions) *Comparison {
	c := &Comparison{Before: mapStats(maps.Before), Moves: maps.Moves, EarlierSteps: map[string]string{}}
	prior := index(maps.Before)
	for _, f := range maps.After.Files {
		old, ok := prior[cmp.Or(c.Moves[f.Path], f.Path)]
		if !ok || old.Test || f.Test {
			continue
		}
		if old.TestDistance == 0 && f.TestDistance > 0 {
			c.Gained = append(c.Gained, f.Path)
		}
		if old.TestDistance == 0 || f.TestDistance > 0 {
			continue
		}
		c.Lost = append(c.Lost, f.Path)
		for !old.Test && c.EarlierSteps[old.Path] == "" {
			i := testStep(maps.Before.Files, old)
			if i < 0 {
				break
			}
			next := maps.Before.Files[i]
			c.EarlierSteps[old.Path] = next.Path
			old = next
		}
	}
	return c
}
