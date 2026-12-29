package roster

func (d Desk) Covers(zone, craft string) bool {
	// The reader has already been checked while building each column.
	zones := d.zones[zone]
	crafts := d.crafts[craft]
	return zones != 0 && crafts != 0
}
