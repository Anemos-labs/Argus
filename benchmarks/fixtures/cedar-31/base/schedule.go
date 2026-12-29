package kite

// Flying reports whether the team may fly at this tick.
func Flying(slot Slot, tick int) bool {
	return slot.First <= tick && tick < slot.End
}
