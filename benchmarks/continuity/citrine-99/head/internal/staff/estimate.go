// Package staff estimates supplies even for unconfirmed guests.
package staff

import "continuity.invalid/booking/internal/model"

func WelcomePacks(room model.Room, crew int) int {
	return room.Booked + room.Pending + crew
}
