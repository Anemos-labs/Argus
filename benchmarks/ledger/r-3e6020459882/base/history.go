package ledger

import "slices"

type RunRecord struct {
	Project  string
	Number   int
	State    string
	Bookmark bool
}

type Query struct {
	Runs  []RunRecord
	Limit int
}

func Run(q Query) []int {
	result := visible(q)
	slices.Sort(result)
	return result
}
