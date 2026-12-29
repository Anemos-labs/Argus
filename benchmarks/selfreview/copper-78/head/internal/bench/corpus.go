package bench

import (
	"regexp"
)

type expectation struct {
	Path        string `json:"path"`
	Start       int    `json:"start"`
	End         int    `json:"end"`
	Category    string `json:"category"`
	Pattern     string `json:"pattern"`
	Description string `json:"description"`
	re          *regexp.Regexp
}

type fixture struct {
	ID         string        `json:"id"`
	Suite      string        `json:"suite"`
	Split      string        `json:"split"`
	Language   string        `json:"language"`
	Title      string        `json:"title"`
	Pair       string        `json:"pair"`
	Expected   []expectation `json:"expected"`
	base, head snapshot
	digest     string
}

type snapshot map[string][]byte
