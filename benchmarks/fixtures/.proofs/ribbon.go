package main

import (
	"example.invalid/ribbon"
	"fmt"
)

func main() {
	failed := 0
	for mask := 0; mask < 8; mask++ {
		r := ribbon.Ribbon{Jury: mask&1 != 0, Crowd: mask&2 != 0, Paused: mask&4 != 0}
		expected := mask == 1 || mask == 2 || mask == 3
		if ribbon.Display(r) != expected {
			failed++
		}
	}
	fmt.Printf("{\"precedence\":[8,%d]}\n", failed)
}
