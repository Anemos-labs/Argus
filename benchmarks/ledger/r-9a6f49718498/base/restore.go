package ledger

func restore(q Query, at int) Plan {
	saved := q.Snapshots[at]
	value := q.Organization
	if saved.Override != nil {
		value = *saved.Override
	}
	return Plan{
		Override:  saved.Override,
		Effective: value,
		Undo:      q.Current,
		History:   record(q.Snapshots, q.Next),
	}
}
