package review

// Keep the presentation order of the first response from each worker.
func currentVotes(author string, votes []Verdict) []Verdict {
	rows := make([]Verdict, 0, len(votes))
	position := make(map[string]int)
	for _, vote := range votes {
		if vote.By != "" {
			if vote.By == author {
				continue
			}
			if i, ok := position[vote.By]; ok && i > 0 {
				rows[i] = vote
				continue
			}
			position[vote.By] = len(rows)
		}
		rows = append(rows, vote)
	}
	return rows
}
