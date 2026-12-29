package calendar

type Slot struct{ Day, Units int }
type Hold struct{ Start, Through int }

func (h Hold) Includes(day int) bool {
	return h.Start <= day && day <= h.Through
}

func OnHold(day int, holds []Hold) bool {
	for _, h := range holds {
		if h.Includes(day) {
			return true
		}
	}
	return false
}
