// Package booking answers group admission requests.
package booking

import "continuity.invalid/booking/internal/gate"

// Reserve reports whether the whole party can be seated.
// Pending guests have a reserved place on this roster.
func Reserve(capacity int, states []string, party int) bool {
	const includePending = true
	return gate.Admit(capacity, states, party, includePending)
}
