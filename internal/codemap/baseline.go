package codemap

import (
	"context"
	"errors"
	"os"
	"strings"
)

// ErrPartialMap means the exact baseline exists and is searchable, but
// analysis encountered a coverage limit. Repeating the same scan may not
// change that. Maintenance can defer retries until its normal refresh cycle.
var ErrPartialMap = errors.New("codemap: baseline coverage is partial")

// MatchesBase checks the installed project's saved search index against an
// independently verified default-branch commit. Supply the service CacheDir,
// Installation, stable RepositoryID, Repo and Base. No checkout is opened.
//
// Only an intact, complete index with current parsers returns true. Missing, stale or damaged
// snapshots and overlay requests return false, nil. An exact but limited
// index returns false, ErrPartialMap. UI sampling alone is not a limit on
// the saved graph. Other errors indicate cancellation or a storage problem.
func MatchesBase(ctx context.Context, req Request) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if req.RepositoryID <= 0 || req.Head != "" || req.MergeBase != "" || req.Rebuild || req.SupportingInputs {
		return false, nil
	}
	base, err := readBaseline(ctx, req, checkIndex)
	if errors.Is(err, ErrNoMap) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if base.parser != parserRevision {
		return false, nil
	}
	if base.resolved.partial {
		return false, ErrPartialMap
	}
	return true, nil
}

// Search, trace and maintenance all require the same exact, checksummed
// index. The symbol metadata shares its checksum and need not be decoded.
func readBaseline(ctx context.Context, req Request, mode cacheRead) (*snapshot, error) {
	if !isOID(req.Base) || strings.Trim(req.Base, "0") == "" {
		return nil, ErrNoMap
	}
	store, err := openCache(req, "")
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoMap
	}
	if err != nil {
		return nil, err
	}
	defer store.Close()
	base, err := store.load(mode)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if base == nil || !strings.EqualFold(base.Base, req.Base) {
		return nil, ErrNoMap
	}
	return base, nil
}
