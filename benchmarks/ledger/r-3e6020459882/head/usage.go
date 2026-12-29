package ledger

// The volume chart includes every completed run, including bookmarks.
func completed(rows []RunRecord) map[string]int {
	counts := make(map[string]int)
	for _, row := range rows {
		if row.State == "complete" {
			counts[row.Project]++
		}
	}
	return counts
}
