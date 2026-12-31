package codemap

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// ScanFilter is supplied only by the service. The key identifies the
// default branch, visibility and fixture rules used by Exclude.
type ScanFilter struct {
	Key     string
	Exclude func(string) bool
}

// ScanChanges compares consecutive distinct default-branch maps. The
// earlier map is discarded. All file IDs refer to the CURRENT filtered
// scan, including EarlierCaller. No deleted or former names are retained.
type ScanChanges struct {
	Base      string       `json:"base"`
	Files     int          `json:"files"`
	Tests     int          `json:"tests"`
	Links     int          `json:"links"`
	Partial   bool         `json:"partial,omitempty"`
	Uncertain bool         `json:"uncertain,omitempty"`
	Rows      []ScanChange `json:"rows"`
}

// The counts and test role describe the earlier file. An empty kind means
// identical bytes at the same path, with a change elsewhere in the graph.
type ScanChange struct {
	File          int    `json:"file"`
	Kind          string `json:"kind,omitempty"` // new, moved, edited
	Consumers     int    `json:"consumers,omitempty"`
	Test          bool   `json:"test,omitempty"`
	TestDistance  int    `json:"testDistance,omitempty"`
	TestViaEmbed  bool   `json:"testViaEmbed,omitempty"`
	EarlierCaller *int   `json:"earlierCaller,omitempty"`
}

type savedChanges struct {
	ScanChanges
	Index string `json:"index"`
}

// Bind the numbering to the exact eligible paths, including when a later
// release changes the built-in source filters without changing the parser.
func scanIndex(files []ScanFile) string {
	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Warm reads retain the last comparison, even when a PR adds co-edit
// history. A change of scope starts over. Old untagged snapshots acquire
// their first tag without assuming which branch they came from.
func (s *snapshot) trackScan(ctx context.Context, old *snapshot, filter *ScanFilter) bool {
	if filter == nil || filter.Key == "" || s.ScanKey == filter.Key {
		return false
	}
	s.ScanKey, s.Changes = filter.Key, nil
	if old != nil && old.Base != s.Base && old.ScanKey == filter.Key {
		s.Changes = scanDifferences(ctx, old, s, filter.Exclude)
	}
	return true
}

func scanDifferences(ctx context.Context, old, now *snapshot, exclude func(string) bool) *savedChanges {
	// Reuse the two graphs already in memory. Never start another checkout,
	// resolve imports again or spend the last seconds of a review on this.
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 5*time.Second {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	selection := scanSelection{exclude, make(map[string]bool, len(old.Files))}
	before, err := scanGraph(ctx, old, selection, true)
	if err != nil {
		return nil
	}
	after, err := scanGraph(ctx, now, selection, true)
	if err != nil {
		return nil
	}
	maps := Revisions{Before: before, After: after, Moves: exactMoves(old, now, before.Files, after.Files)}
	links := maps.CompareTestLinks()
	ids := make(map[string]int, len(after.Files))
	for i, f := range after.Files {
		ids[cmp.Or(maps.Moves[f.Path], f.Path)] = i
	}
	d := &savedChanges{Index: scanIndex(after.Files), ScanChanges: ScanChanges{
		Base: before.Base, Files: len(before.Files), Tests: before.Tests, Links: before.Links,
		Partial: before.Partial, Uncertain: before.Unresolved > 0 || before.Tentative > 0,
		Rows: []ScanChange{},
	}}
	for i, f := range after.Files {
		if ctx.Err() != nil {
			return nil
		}
		prior := links.old[cmp.Or(maps.Moves[f.Path], f.Path)]
		if prior == nil {
			d.Rows = append(d.Rows, ScanChange{File: i, Kind: "new"})
			continue
		}
		row := ScanChange{File: i, Consumers: prior.Consumers, Test: prior.Test,
			TestDistance: prior.TestDistance, TestViaEmbed: prior.TestViaEmbed}
		switch {
		case f.Path != prior.Path:
			row.Kind = "moved"
		case old.Files[f.Path].OID != now.Files[f.Path].OID:
			row.Kind = "edited"
		case f.Test == prior.Test && f.Consumers == prior.Consumers &&
			f.TestDistance == prior.TestDistance && f.TestViaEmbed == prior.TestViaEmbed:
			continue
		}
		if !f.Test && f.TestDistance == 0 && prior.TestDistance != 0 {
			if id, ok := ids[links.EarlierSteps[prior.Path]]; ok {
				row.EarlierCaller = &id
			}
		}
		d.Rows = append(d.Rows, row)
	}
	return d
}

// Treat invalid optional data like a missing comparison. The current scan
// is still useful, and nothing from an earlier map should target a wrong row.
func (d *savedChanges) valid(now ScanReport) bool {
	if d == nil || !isOID(d.Base) || len(d.Base) != len(now.Base) || d.Base == now.Base ||
		d.Files < 0 || d.Files > maxFiles || d.Tests < 0 || d.Tests > d.Files ||
		d.Links < 0 || d.Links > maxEdges || d.Rows == nil || len(d.Rows) > len(now.Files) ||
		d.Index != scanIndex(now.Files) {
		return false
	}
	last, matched := -1, len(now.Files)
	for _, r := range d.Rows {
		if r.File <= last || r.File >= len(now.Files) || r.Consumers < 0 || r.Consumers > d.Links ||
			r.TestDistance < 0 || r.TestDistance > d.Links ||
			r.TestDistance > 0 && (r.Test || d.Tests == 0 || r.TestDistance >= d.Files) ||
			r.TestViaEmbed && r.TestDistance == 0 {
			return false
		}
		last = r.File
		switch r.Kind {
		case "new":
			if r.Test || r.Consumers != 0 || r.TestDistance != 0 {
				return false
			}
			matched--
		case "", "moved", "edited":
		default:
			return false
		}
		if id := r.EarlierCaller; id != nil && (*id < 0 || *id >= len(now.Files) || *id == r.File ||
			r.TestDistance == 0 || now.Files[r.File].Test || now.Files[r.File].TestDistance > 0) {
			return false
		}
	}
	return matched <= d.Files
}
