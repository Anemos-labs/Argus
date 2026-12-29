package ledger

import "slices"

func windows(rows []RunRecord, limit int) map[int]bool {
	buckets := make(map[string][]int)
	for _, row := range rows {
		if row.State == "complete" && !row.Bookmark {
			buckets[row.Project] = append(buckets[row.Project], row.Number)
		}
	}
	chosen := make(map[int]bool)
	for _, numbers := range buckets {
		slices.Sort(numbers)
		start := max(0, len(numbers)-limit)
		for _, number := range numbers[start:] {
			chosen[number] = true
		}
	}
	return chosen
}
