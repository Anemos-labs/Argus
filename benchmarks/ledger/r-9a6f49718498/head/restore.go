package ledger

func restore(q Query, at int) Plan {
	point := q.Snapshots[at]
	override := historical(point)
	proposal := Plan{Override: override, Effective: q.Organization, Undo: q.Current}
	if override != nil {
		proposal.Effective = *override
	}
	proposal.History = record(q, at)
	return proposal
}
