package kite

// A Slot covers ticks in [First, End). Adjacent teams may share a boundary.
type Slot struct{ First, End int }
