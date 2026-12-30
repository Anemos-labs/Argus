package localcheck

import "github.com/anemos-labs/argus/internal/codemap"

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

func compareTests(maps codemap.Revisions) *Comparison {
	links := maps.CompareTestLinks()
	return &Comparison{Before: mapStats(maps.Before), Moves: maps.Moves,
		Lost: links.Lost, Gained: links.Gained, EarlierSteps: links.EarlierSteps}
}
