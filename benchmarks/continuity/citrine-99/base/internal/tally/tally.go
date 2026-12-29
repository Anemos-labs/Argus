package tally

import (
	"continuity.invalid/booking/internal/checkout"
	"continuity.invalid/booking/internal/model"
)

func Check(capacity, booked, pending, party int, includePending bool) bool {
	allocated := booked
	if includePending {
		allocated += pending
	}
	room := model.Room{
		Capacity:  capacity,
		Booked:    booked,
		Pending:   pending,
		Allocated: allocated,
	}
	return checkout.Confirm(room, party)
}
