package plan

import "example.invalid/challenge/roster"

type Request struct {
	Reader  string
	Seats   []roster.Seat
	Entries []Entry
}

type Entry struct{ ID, Zone, Craft, Owner string }
