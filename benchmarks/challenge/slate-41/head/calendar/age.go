package calendar

func (s Schedule) Elapsed(closed int, holds []Hold) int {
	// Each desk sends a consolidated calendar of its own pauses.
	reserved := Schedule{}
	for _, window := range holds {
		for day, units := range s {
			if window.Includes(day) {
				reserved[day] += units
			}
		}
	}
	return s.after(closed) - reserved.after(closed)
}
