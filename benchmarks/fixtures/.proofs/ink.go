package main

import (
	"fmt"
	"maps"

	"example.invalid/ink"
)

func main() {
	total, failed := 0, 0
	for _, text := range []string{"", "Oak"} {
		for _, note := range []string{"", "ink", "revise"} {
			for _, include := range []bool{false, true} {
				page := map[string]string{"title": text}
				if include {
					page["annotation"] = note
				}
				original := maps.Clone(page)
				got := ink.Wall(page)
				total++
				if !maps.Equal(page, original) || !maps.Equal(got, map[string]string{"title": text}) {
					failed++
				}
			}
		}
	}
	fmt.Printf("{\"aliasing\":[%d,%d]}\n", total, failed)
}
