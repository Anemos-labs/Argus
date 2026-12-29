// Package gate reads one seat per roster entry.
package gate

import "continuity.invalid/booking/internal/tally"

func Admit(capacity int, states []string, party int, includePending bool) bool {
	var booked, pending int
	for _, state := range states {
		switch state {
		case "booked":
			booked++
		case "pending":
			pending++
		}
	}
	return tally.Check(capacity, booked, pending, party, includePending)
}
