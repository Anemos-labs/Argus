package checkout

import (
	"continuity.invalid/booking/internal/fit"
	"continuity.invalid/booking/internal/model"
)

func Confirm(room model.Room, party int) bool {
	if party > room.Capacity {
		return false
	}
	return fit.WholeParty(room, party)
}
