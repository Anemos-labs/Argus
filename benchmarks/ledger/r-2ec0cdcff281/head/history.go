package ledger

func record(q Query, at int) []int {
	rows := q.Snapshots
	numbers := make([]int, len(rows)+1)
	for index, row := range rows {
		numbers[index] = row.Number
	}
	numbers[len(rows)] = q.Next
	return numbers
}
