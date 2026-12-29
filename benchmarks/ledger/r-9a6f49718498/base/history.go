package ledger

func record(rows []Snapshot, next int) []int {
	numbers := make([]int, 0, len(rows)+1)
	for _, row := range rows {
		numbers = append(numbers, row.Number)
	}
	return append(numbers, next)
}
