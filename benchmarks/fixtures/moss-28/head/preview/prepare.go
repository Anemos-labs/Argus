package preview

import (
	"maps"

	"example.invalid/ink/layout"
)

// Prepare makes a printable version of the current page.
func Prepare(page map[string]string) map[string]string {
	proof := maps.Clone(page)
	if proof == nil {
		proof = make(map[string]string)
	}
	layout.ForWall(proof)
	return proof
}
