package review

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/webhook"
)

// SavedScanFilter binds both sides of a comparison to the same trusted
// default branch, visibility and path settings. Keep the patterns themselves
// out of the map. Installation and repository IDs already scope its cache.
func SavedScanFilter(branch string, private bool, patterns []string) *codemap.ScanFilter {
	if !ValidFixturePaths(patterns) {
		return &codemap.ScanFilter{Exclude: func(string) bool { return true }}
	}
	patterns = slices.Clone(patterns)
	filter := &codemap.ScanFilter{Exclude: func(p string) bool { return IsFixturePath(patterns, p) }}
	if branch == "" {
		return filter
	}
	key := fmt.Sprintf("%t\x00%s\x00%s", private, branch, strings.Join(patterns, "\x00"))
	filter.Key = fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	return filter
}

var fixtureDirectory = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// ValidFixturePaths accepts only repository-rooted directory trees, with a
// literal first component. A single star consumes exactly one directory.
func ValidFixturePaths(patterns []string) bool {
	if len(patterns) > 16 {
		return false
	}
	for _, pattern := range patterns {
		prefix, ok := strings.CutSuffix(pattern, "/**")
		if !ok || len(pattern) > 256 {
			return false
		}
		for i, part := range strings.Split(prefix, "/") {
			if i > 0 && part == "*" {
				continue
			}
			if part == "." || part == ".." || !fixtureDirectory.MatchString(part) {
				return false
			}
		}
	}
	return true
}

func matchesFixture(pattern, path string) bool {
	for pattern != "**" {
		part, rest, ok := strings.Cut(pattern, "/")
		dir, tail, found := strings.Cut(path, "/")
		if !ok || !found || dir == "" || dir == "." || dir == ".." || part != "*" && part != dir {
			return false
		}
		pattern, path = rest, tail
	}
	return path != ""
}

// IsFixturePath matches a repository-relative path against validated project
// patterns. Apply it before assembling either review evidence or scan results.
func IsFixturePath(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if matchesFixture(pattern, name) {
			return true
		}
	}
	return false
}

// checkRequirements has already consumed the complete inventory. Filter only
// the task list for an explicitly previewed file-only review. The project
// setting cannot change evidence used by policy, supply or revision checks.
func modelScope(cfg Config, j webhook.Job, diff changes.Diff) (changes.Diff, int) {
	if !cfg.Restricted || !cfg.FileOnly || j.Reason != "manual" || j.Approval == nil || !j.Approval.Restricted || len(cfg.FixturePaths) == 0 || !ValidFixturePaths(cfg.FixturePaths) {
		return diff, 0
	}
	pieces := make([]changes.Diff, 0, len(diff.Pieces))
	for _, piece := range diff.Pieces {
		if len(piece.Files) == 1 && !piece.Files[0].Gitlink && IsFixturePath(cfg.FixturePaths, piece.Files[0].Path) {
			continue
		}
		pieces = append(pieces, piece)
	}
	fixtures := len(diff.Pieces) - len(pieces)
	diff.Pieces = pieces
	return diff, fixtures
}
