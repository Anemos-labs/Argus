package roster

type Seat struct {
	Reader, Zone, Craft string
	Active              bool
}

func (seat Seat) Current(reader string) bool {
	return seat.Active && seat.Reader == reader
}
