package codemap

import (
	"cmp"
	"slices"
	"strings"
)

// TestEvidence adds observations available only to the local scan. Measured
// means some matching counters exist, even if they cover very little.
type TestEvidence struct {
	Measured bool
	Missed   bool
	Lost     bool
}

// TestPriorities returns indices into the original scan. Prefer measured
// misses to a lost static path. Without either, suggest looking for tests
// only on frequently edited or shared code far from mapped tests. Counters
// with no recorded misses remove this last suggestion without implying that
// the file was fully tested. Never use this order to decide a merge check.
func TestPriorities(files []ScanFile, evidence map[string]TestEvidence) []int {
	const (
		miss = iota
		lost
		noPath
		packaged
		distant
	)
	tiers := make([]int, len(files))
	var rows []int
	for i, f := range files {
		if f.Test {
			continue
		}
		e := evidence[f.Path]
		switch {
		case e.Missed:
			tiers[i] = miss
		case e.Lost:
			tiers[i] = lost
		case e.Measured || f.RecentEdits < minShared && f.Consumers < 3:
			continue
		case f.TestDistance == 0:
			tiers[i] = noPath
		case f.TestViaEmbed:
			tiers[i] = packaged
		case f.TestDistance > 3:
			tiers[i] = distant
		default:
			continue
		}
		rows = append(rows, i)
	}
	// No percentage or synthetic risk score. Each sort key is visible
	// to the reader. Do not compare line totals with Go block totals.
	slices.SortFunc(rows, func(i, j int) int {
		a, b := files[i], files[j]
		return cmp.Or(cmp.Compare(tiers[i], tiers[j]),
			cmp.Compare(b.RecentEdits, a.RecentEdits),
			cmp.Compare(b.Consumers, a.Consumers),
			strings.Compare(a.Path, b.Path))
	})
	return rows
}
