package bundle

// Bundles counts packs of up to width bookmarks needed for the print run.
// The studio accepts 0..1000 bookmarks and widths in 1..1000.
func Bundles(count, width int) int {
	if count == 0 {
		return 0
	}
	return 1 + (count-1)/width
}
