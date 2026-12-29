package codemap

import (
	"context"
	"errors"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxMatches   = 24
	maxNeighbors = 64
)

// ErrNoMap indicates that the requested installation, repository and base
// commit have no current, intact baseline snapshot.
var ErrNoMap = errors.New("codemap: baseline unavailable")

// ErrInvalidQuery indicates an empty, overlong or non-printable path query.
var ErrInvalidQuery = errors.New("codemap: expected a printable path query of 1 to 320 bytes")

// Neighborhood shows the first matching path and its direct relationships.
// Matches includes Focus. Total is the number of matches before sampling.
type Neighborhood struct {
	Base      string   `json:"base"`
	Focus     string   `json:"focus"`
	Matches   []string `json:"matches"`
	Total     int      `json:"total"`
	Incoming  []Link   `json:"incoming"`
	Outgoing  []Link   `json:"outgoing"`
	Partial   bool     `json:"partial"`
	Truncated bool     `json:"truncated"`
}

// Lookup searches the exact requested baseline. The caller derives
// Installation, RepositoryID, Repo, CacheDir and Base from authorized project
// state. It never resolves query as a filesystem path, accesses a checkout,
// invokes Git, or updates a snapshot. A path match wins over substrings.
func Lookup(ctx context.Context, req Request, query string) (Neighborhood, error) {
	if err := ctx.Err(); err != nil {
		return Neighborhood{}, err
	}
	if strings.TrimSpace(query) == "" || len(query) > maxPathBytes || !utf8.ValidString(query) ||
		strings.IndexFunc(query, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return Neighborhood{}, ErrInvalidQuery
	}
	if !isOID(req.Base) {
		return Neighborhood{}, ErrNoMap
	}
	store, err := openCache(req, "")
	if errors.Is(err, os.ErrNotExist) {
		return Neighborhood{}, ErrNoMap
	}
	if err != nil {
		return Neighborhood{}, err
	}
	defer store.Close()
	base, err := store.read()
	if err != nil {
		return Neighborhood{}, err
	}
	if base == nil || !strings.EqualFold(base.Base, req.Base) {
		return Neighborhood{}, ErrNoMap
	}
	result := Neighborhood{Base: base.Base, Matches: []string{}, Incoming: []Link{}, Outgoing: []Link{}, Partial: base.Skipped > 0}
	g, err := resolve(ctx, base.Files)
	if err != nil {
		return Neighborhood{}, err
	}
	result.Partial = result.Partial || g.partial
	addMatch := func(p string) {
		result.Total++
		if len(result.Matches) < maxMatches {
			result.Matches = append(result.Matches, p)
		} else {
			result.Truncated = true
		}
	}
	if base.Files[query] != nil {
		addMatch(query)
	}
	needle := strings.ToLower(query)
	for _, p := range g.paths {
		result.Partial = result.Partial || base.Files[p].Partial
		if p != query && strings.Contains(strings.ToLower(p), needle) {
			addMatch(p)
		}
	}
	result.Truncated = result.Truncated || result.Partial
	if result.Total == 0 {
		return result, ctx.Err()
	}
	result.Focus = result.Matches[0]
	appendBounded := func(dst *[]Link, l Link) {
		if len(*dst) >= maxNeighbors {
			result.Truncated = true
			return
		}
		*dst = append(*dst, l)
	}
	for _, l := range g.links {
		if l.From == result.Focus {
			appendBounded(&result.Outgoing, l)
		}
		if l.To == result.Focus {
			appendBounded(&result.Incoming, l)
		}
	}
	return result, ctx.Err()
}
