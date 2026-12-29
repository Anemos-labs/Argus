// Package booking answers group admission requests.
package booking

import "continuity.invalid/booking/internal/gate"

// Reserve reports whether the whole party can be seated.
// Pending guests are on an interest list until booked.
func Reserve(capacity int, states []string, party int) bool {
	const includePending = false
	return gate.Admit(capacity, states, party, includePending)
}
