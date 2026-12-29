package calendar

func Age(closed, now int, openings []Slot, holds []Hold) int {
	total := 0
	for _, s := range openings {
		if closed < s.Day && s.Day <= now && !OnHold(s.Day, holds) {
			total += s.Units
		}
	}
	return total
}
