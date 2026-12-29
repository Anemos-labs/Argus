package plan

func Guide(entries []Entry) []string {
	lines := []string{}
	for _, entry := range entries {
		lines = append(lines, entry.ID)
	}
	return lines
}
