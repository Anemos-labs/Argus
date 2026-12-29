package fit

import "continuity.invalid/booking/internal/model"

func WholeParty(room model.Room, party int) bool {
	occupied := room.Booked
	return party <= room.Capacity-occupied
}
