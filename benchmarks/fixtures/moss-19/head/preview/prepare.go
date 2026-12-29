package preview

import "example.invalid/ink/layout"

// Prepare makes a printable version of the current page.
func Prepare(page map[string]string) map[string]string {
	proof := page
	if proof == nil {
		proof = make(map[string]string)
	}
	layout.ForWall(proof)
	return proof
}
