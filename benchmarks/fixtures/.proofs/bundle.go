package main

import (
	"fmt"

	"example.invalid/bundle"
)

func main() {
	total, failed := 0, 0
	for count := 0; count <= 1000; count++ {
		for width := 1; width <= 1000; width++ {
			total++
			got := bundle.Bundles(count, width)
			// Minimality and capacity characterize the answer without a division.
			if got < 0 || got*width < count || (got-1)*width >= count {
				failed++
			}
		}
	}
	fmt.Printf("{\"rounding\":[%d,%d]}\n", total, failed)
}
