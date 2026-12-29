package ink

import "example.invalid/ink/preview"

// Wall prepares a display copy. The original page must keep every annotation
// for the tutor's next session, including when a preview is cancelled.
func Wall(page map[string]string) map[string]string {
	return preview.Prepare(page)
}
