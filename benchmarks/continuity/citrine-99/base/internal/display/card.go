// Package display shows the confirmed count separately from requests.
package display

import "continuity.invalid/booking/internal/model"

func FrontDesk(room model.Room) [2]int {
	return [2]int{room.Booked, room.Pending}
}

func AdmissionShare(room model.Room) int {
	return 100 * room.Allocated / room.Capacity
}
