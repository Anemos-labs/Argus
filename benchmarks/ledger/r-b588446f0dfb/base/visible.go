package ledger

func visible(q Query) []int {
	result := []int{}
	for _, row := range q.Runs {
		if row.State == "running" || row.Bookmark || newer(row, q.Runs) < q.Limit {
			result = append(result, row.Number)
		}
	}
	return result
}
