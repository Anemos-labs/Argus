package ledger

func newer(row RunRecord, all []RunRecord) int {
	count := 0
	for _, other := range all {
		if other.Project != row.Project || other.State != "complete" || other.Bookmark {
			continue
		}
		if other.Number > row.Number {
			count++
		}
	}
	return count
}
