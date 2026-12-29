package harness

// GroupSize assigns the remainder to the first entries in roster order.
func GroupSize(team, models, i int) int {
	if models < 1 || i < 0 || i >= models || team < 1 {
		return 0
	}
	n := team / models
	if i < team%models {
		n++
	}
	return n
}
