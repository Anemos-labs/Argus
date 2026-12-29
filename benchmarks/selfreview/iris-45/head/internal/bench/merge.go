package bench

// Combine observations for the same fixture family.
func merge(past, next familyResult) familyResult {
	return familyResult{
		missing:  past.missing && next.missing,
		affected: past.affected || next.affected,
	}
}
