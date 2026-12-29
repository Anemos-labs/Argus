package main

import (
	"example.invalid/kite"
	"fmt"
)

func main() {
	total, failed := 0, 0
	for first := -2; first <= 4; first++ {
		for end := first; end <= 5; end++ {
			slot := kite.Slot{First: first, End: end}
			for tick := -3; tick <= 6; tick++ {
				total++
				if kite.Flying(slot, tick) != (tick >= first && tick < end) {
					failed++
				}
			}
		}
	}
	fmt.Printf("{\"expiry\":[%d,%d]}\n", total, failed)
}
