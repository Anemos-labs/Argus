package bench

// anchorCounts is absent in older checkpoints. A present object records
// measured zeros as well as positive counts. Only the first six counters
// partition text-only pairs. DifferentFile describes two "neither" endpoints.
type anchorCounts struct {
	EarlierOne    int `json:"earlier_1"`
	EarlierNear   int `json:"earlier_2_3"`
	EarlierFar    int `json:"earlier_4_plus"`
	LaterOne      int `json:"later_1"`
	LaterNear     int `json:"later_2_3"`
	LaterFar      int `json:"later_4_plus"`
	DifferentFile int `json:"different_file"`
}

func (c anchorCounts) textOnly() int {
	return c.EarlierOne + c.EarlierNear + c.EarlierFar + c.LaterOne + c.LaterNear + c.LaterFar
}

func (c anchorCounts) valid(d diagnostics) bool {
	for _, n := range [...]int{c.EarlierOne, c.EarlierNear, c.EarlierFar, c.LaterOne, c.LaterNear, c.LaterFar, c.DifferentFile} {
		if n < 0 || n > maxFindings {
			return false
		}
	}
	return c.textOnly() == d.TextOnly && c.DifferentFile <= min(d.NeitherFP, d.NeitherFN)
}

func (c *anchorCounts) add(v anchorCounts) {
	c.EarlierOne += v.EarlierOne
	c.EarlierNear += v.EarlierNear
	c.EarlierFar += v.EarlierFar
	c.LaterOne += v.LaterOne
	c.LaterNear += v.LaterNear
	c.LaterFar += v.LaterFar
	c.DifferentFile += v.DifferentFile
}

// Called only for disjoint inclusive ranges. Adjacent endpoints are one
// line apart. Cap the transient signed gap before aggregating it.
func nearestGap(first, last, wantFirst, wantLast int) int {
	if last < wantFirst {
		return max(-4, last-wantFirst)
	}
	if first > wantLast {
		return min(4, first-wantLast)
	}
	return 0
}

func (c *anchorCounts) observe(gap int) {
	switch gap {
	case -1:
		c.EarlierOne++
	case -2, -3:
		c.EarlierNear++
	case -4:
		c.EarlierFar++
	case 1:
		c.LaterOne++
	case 2, 3:
		c.LaterNear++
	case 4:
		c.LaterFar++
	}
}
