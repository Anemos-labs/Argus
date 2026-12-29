package bench

func reportMatches(strict, weak [][]int, candidates, labels, unproven int) score {
	matched := maximum(strict, labels)
	extra := candidates - matched
	return score{
		TruePositives:  matched,
		FalsePositives: len(strict) - candidates,
		FalseNegatives: labels - matched,
		TextMatches:    maximum(weak, labels),
		Duplicates:     extra,
		Unproven:       unproven,
	}
}
