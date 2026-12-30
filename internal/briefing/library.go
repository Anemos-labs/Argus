package briefing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Match the code map's repository budget. A single optional file can be
// much larger than a prompt. It must still pass screening in its entirety.
const (
	maxLibraryFiles = 12_000
	maxLibraryBytes = 64 << 20
	maxLibraryTree  = 20 << 20
	maxLibraryBlob  = 512 << 10
)

// Library belongs to one job and one exact revision. No path or identifier
// supplied by a model participates in a Git or filesystem operation.
type Library struct {
	head    string
	files   []*file
	byPath  map[string]*file
	limited bool
}

func (l *Library) String() string            { return fmt.Sprintf("briefing: %d searchable files", len(l.files)) }
func (l *Library) GoString() string          { return l.String() }
func (l *Library) Len() int                  { return len(l.files) }
func (l *Library) Limited() bool             { return l.limited }
func (l *Library) Contains(name string) bool { return l.byPath[name] != nil }

// OpenLibrary inspects the tree at HEAD, regardless of the size of the UI
// map sample. Priority determines which files survive resource limits, never
// eligibility. Ignore excludes project-specific fixtures and withheld paths.
func OpenLibrary(ctx context.Context, dir, head string, priority []string, ignore func(string) bool) (*Library, error) {
	head = strings.ToLower(head)
	g, err := openRepository(ctx, dir, head)
	if err != nil {
		return nil, err
	}
	l := &Library{head: head, byPath: map[string]*file{}}
	tree, err := g.read(ctx, "", maxLibraryTree, "ls-tree", "-r", "--full-tree", "-l", "-z", head, "--")
	if errors.Is(err, errLimit) {
		// Optional lookup cannot invalidate an otherwise complete PR diff.
		l.limited = true
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	var candidates []*file
	index := make(map[string]*file)
	for len(tree) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry, tail, ok := bytes.Cut(tree, []byte{0})
		if !ok {
			return nil, errGit
		}
		tree = tail
		meta, raw, ok := bytes.Cut(entry, []byte{'\t'})
		if !ok {
			return nil, errGit
		}
		fields := strings.Fields(string(meta))
		if len(fields) != 4 || len(fields[2]) != len(head) || !objectID(fields[2]) {
			return nil, errGit
		}
		if fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
			continue
		}
		name := string(raw)
		if !SourceCandidate(name) || ignore != nil && ignore(name) {
			continue
		}
		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || size < 0 || index[name] != nil {
			return nil, errGit
		}
		if size > maxLibraryBlob {
			l.limited = true
			continue
		}
		if size == 0 {
			continue
		}
		f := &file{name: name, id: fields[2], size: int(size)}
		index[name] = f
		candidates = append(candidates, f)
	}
	var selected []*file
	remaining := maxLibraryBytes
	selectFile := func(name string) {
		f := index[name]
		if f == nil {
			return
		}
		delete(index, name)
		if len(selected) >= maxLibraryFiles || f.size > remaining {
			l.limited = true
			return
		}
		remaining -= f.size
		selected = append(selected, f)
	}
	for _, name := range priority {
		selectFile(name)
	}
	prioritizeGuides(priority, candidates, selectFile)
	for _, f := range candidates {
		selectFile(f.name)
	}
	// Read in modest batches so temporary buffers stay small. Count every
	// path, including repeated blob IDs, against the uncompressed byte cap.
	for len(selected) > 0 {
		n, size := 0, 0
		for n < len(selected) && size < 4<<20 {
			size += selected[n].size
			n++
		}
		if err := g.blobs(ctx, selected[:n]); err != nil {
			return nil, err
		}
		for _, f := range selected[:n] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !safeText(f.data) {
				continue
			}
			l.files = append(l.files, f)
			l.byPath[f.name] = f
		}
		selected = selected[n:]
	}
	slices.SortFunc(l.files, func(a, b *file) int { return strings.Compare(a.name, b.name) })
	return l, ctx.Err()
}
