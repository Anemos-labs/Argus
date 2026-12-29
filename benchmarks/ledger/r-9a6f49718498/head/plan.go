package ledger

import "slices"

type Snapshot struct {
	Number       int
	Organization int
	Override     *int
}

type Query struct {
	Organization int
	Current      *int
	Target       int
	Next         int
	Snapshots    []Snapshot
}

type Plan struct {
	Override  *int
	Effective int
	Undo      *int
	History   []int
}

func Run(q Query) Plan {
	at := slices.IndexFunc(q.Snapshots, func(s Snapshot) bool { return s.Number == q.Target })
	return restore(q, at)
}
