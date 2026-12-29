package preview

import "example.invalid/ink/layout"

// Prepare makes a printable version of the current page.
func Prepare(page map[string]string) map[string]string {
	proof := make(map[string]string, len(page))
	for name, value := range page {
		proof[name] = value
	}
	layout.ForWall(proof)
	return proof
}
