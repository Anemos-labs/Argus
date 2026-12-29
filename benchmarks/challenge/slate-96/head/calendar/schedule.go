package calendar

type Schedule map[int]int

func Scheduled(openings []Slot, now int) Schedule {
	days := Schedule{}
	for _, s := range openings {
		if s.Day <= now {
			days[s.Day] = s.Units
		}
	}
	return days
}

func (s Schedule) after(closed int) int {
	total := 0
	for day, units := range s {
		if day > closed {
			total += units
		}
	}
	return total
}
