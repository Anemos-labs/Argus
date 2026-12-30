package changes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxSnapshotBlob  = 1 << 20
	maxSnapshotBytes = 4 << 20
)

// Snapshot holds complete, untrusted Git text for one selected changed path.
// A nil side means the path was absent. An empty file has a non-nil slice.
// Keep the contents in memory and out of logs and serialized reports.
type Snapshot struct {
	Path          string
	Before, After []byte `json:"-"`
}

func (s Snapshot) String() string {
	return fmt.Sprintf("snapshot: %d bytes before, %d after", len(s.Before), len(s.After))
}
func (s Snapshot) GoString() string { return s.String() }

// Snapshots compares two full commit IDs. The caller supplies a local path
// predicate for the manifests it understands. Renames appear as separate
// deletions and additions. The bool indicates that the path list or at least
// one selected pair was incomplete. No individual side is ever abbreviated.
func Snapshots(ctx context.Context, dir, base, head string, selectPath func(string) bool) ([]Snapshot, bool, error) {
	if selectPath == nil {
		return nil, false, errors.New("changes: missing snapshot path selector")
	}
	if !validID(base) || !validID(head) {
		return nil, false, errors.New("changes: expected full commit IDs")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base, head = strings.ToLower(base), strings.ToLower(head)
	g, err := openGit(ctx, dir, base, head)
	if err != nil {
		return nil, false, err
	}
	pairs, partial, err := g.selectedPairs(base, head, selectPath)
	if err != nil {
		return nil, false, err
	}
	var result []Snapshot
	for _, p := range pairs {
		result = append(result, Snapshot{Path: p.edit.path, Before: bytes.Clone(p.before), After: bytes.Clone(p.after)})
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return result, partial, nil
}

// Keep the Git IDs with each pair for local line tracking. Only the
// public snapshot API makes independent copies of the selected bytes.
type blobPair struct {
	edit          change
	before, after []byte
}

func (g git) selectedPairs(base, head string, selectPath func(string) bool) ([]blobPair, bool, error) {
	edits, skipped, err := g.listMatching(base, head, selectPath)
	if err != nil {
		return nil, false, err
	}
	sizes, err := g.blobSizes(blobIDs(edits, true))
	if err != nil {
		return nil, false, err
	}
	// Reserve both sides before requesting any contents. Repeated Git IDs
	// count on every occurrence, even when the transfer is deduplicated.
	partial := skipped.partial
	left := maxSnapshotBytes
	var selected []change
	for _, c := range edits {
		a, aok := sizes[c.old]
		b, bok := sizes[c.new]
		if !c.regular() || !aok || !bok || a > maxSnapshotBlob || b > maxSnapshotBlob || a+b > left {
			partial = true
			continue
		}
		left -= a + b
		selected = append(selected, c)
	}
	blobs, err := g.readBlobs(blobIDs(selected, true), sizes, maxSnapshotBlob, maxSnapshotBytes)
	if err != nil {
		return nil, false, err
	}
	var result []blobPair
	for _, c := range selected {
		a, aok := blobs[c.old]
		b, bok := blobs[c.new]
		if !aok || !bok || !text(a) || !text(b) {
			partial = true
			continue
		}
		result = append(result, blobPair{c, a, b})
	}
	if err := g.ctx.Err(); err != nil {
		return nil, false, err
	}
	return result, partial, nil
}
