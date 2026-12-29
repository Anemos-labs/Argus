package ribbon

// Display reports whether a ribbon can go on the team board.
func Display(r Ribbon) bool {
	if r.Paused {
		return false
	}
	return r.Jury || r.Crowd
}
