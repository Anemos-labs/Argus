// This adapter sees requests and output IDs only.
package main

import (
	"bytes"
	"encoding/json"
	"os"

	plan "example.invalid/challenge"
)

func freeze(requests []plan.Request) []byte {
	b, err := json.Marshal(requests)
	if err != nil {
		panic(err)
	}
	return b
}

func main() {
	var requests []plan.Request
	decoder := json.NewDecoder(os.Stdin)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&requests); err != nil {
		panic(err)
	}
	before := freeze(requests)
	out := make([][]string, len(requests))
	for i, req := range requests {
		out[i] = plan.Select(req)
	}
	if !bytes.Equal(before, freeze(requests)) {
		panic("a request was modified")
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
