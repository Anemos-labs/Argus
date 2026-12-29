package fit

import "continuity.invalid/booking/internal/model"

func WholeParty(room model.Room, party int) bool {
	occupied := room.Booked + room.Pending
	return party <= room.Capacity-occupied
}
