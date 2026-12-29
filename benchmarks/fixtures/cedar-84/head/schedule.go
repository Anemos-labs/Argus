package kite

// Flying reports whether the team may fly at this tick.
func Flying(slot Slot, tick int) bool {
	if tick < slot.First {
		return false
	}
	return tick <= slot.End
}
