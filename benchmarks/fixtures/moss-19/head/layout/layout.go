package layout

// ForWall removes the tutor's annotation before hanging a page.
func ForWall(fields map[string]string) {
	delete(fields, "annotation")
}
