package roster

// A bit identifies the row on the daily appointment sheet.
type Desk struct{ zones, crafts map[string]uint64 }

func NewDesk(reader string, seats []Seat) Desk {
	d := Desk{zones: map[string]uint64{}, crafts: map[string]uint64{}}
	for row, s := range seats {
		if !s.Current(reader) {
			continue
		}
		code := uint64(1) << row
		d.zones[s.Zone] |= code
		d.crafts[s.Craft] |= code
	}
	return d
}
