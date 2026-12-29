package ribbon

// Display reports whether a ribbon can go on the team board.
func Display(r Ribbon) bool {
	return (r.Jury || r.Crowd) && !r.Paused
}
