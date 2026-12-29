package harness

// boundary returns the number of workers in the first groups.
func boundary(team, models, groups int) int {
	each, spare := team/models, team%models
	return groups*each + max(0, groups-(models-spare))
}
