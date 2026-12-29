package plan

func Guide(entries []Entry) []string {
	// Every ID appears on the stall map.
	lines := make([]string, len(entries))
	for i, entry := range entries {
		lines[i] = entry.ID
	}
	return lines
}
