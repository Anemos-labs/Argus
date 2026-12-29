package roster

func Covers(reader string, seats []Seat, zone, craft string) bool {
	for _, s := range seats {
		if s.Current(reader) && s.Zone == zone && s.Craft == craft {
			return true
		}
	}
	return false
}
