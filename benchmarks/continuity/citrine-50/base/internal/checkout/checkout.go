package checkout

import (
	"continuity.invalid/booking/internal/fit"
	"continuity.invalid/booking/internal/model"
)

func Confirm(room model.Room, party int) bool {
	if party > room.Capacity {
		return false
	}
	remaining := room.Capacity - room.Allocated
	return fit.WholeParty(remaining, party)
}
