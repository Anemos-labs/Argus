// Package model describes a roster snapshot shared with reporting.
package model

type Room struct {
	Capacity  int
	Booked    int
	Pending   int
	Allocated int
}
