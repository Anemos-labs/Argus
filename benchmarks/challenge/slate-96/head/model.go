package plan

import "example.invalid/challenge/calendar"

type Packet struct {
	ID     string
	Closed int
	Holds  []calendar.Hold
}

type Request struct {
	Now      int
	Packets  []Packet
	Openings []calendar.Slot
}
