package bundle

// Bundles counts packs of up to width bookmarks needed for the print run.
// The studio accepts 0..1000 bookmarks and widths in 1..1000.
func Bundles(count, width int) int {
	packs := count / width
	if count%width != 0 {
		packs++
	}
	return packs
}
