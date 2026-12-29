package codemap

import (
	"strings"
)

func secondary(path, query, needle string) bool {
	// The requested path already has a reserved position when present.
	if strings.EqualFold(path, query) {
		return false
	}
	return strings.Contains(strings.ToLower(path), needle)
}
