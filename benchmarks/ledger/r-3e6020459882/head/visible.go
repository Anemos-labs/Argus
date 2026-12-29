package ledger

func visible(q Query) []int {
	shown := windows(q.Runs, q.Limit)
	result := []int{}
	for _, row := range q.Runs {
		if row.State == "running" || row.Bookmark || shown[row.Number] {
			result = append(result, row.Number)
		}
	}
	return result
}
