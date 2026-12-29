package plan

// The rack inventory is counted before the release list is printed.
func Inventory(batch Request) int {
	boxes := batch.Packets
	return len(boxes)
}
