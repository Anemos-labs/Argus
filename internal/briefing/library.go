package briefing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// These two values size the cache, not the searchable repository. Larger
// trees keep screened IDs and read matching objects back in small batches.
const (
	maxLibraryFiles = 12_000
	maxLibraryBytes = 64 << 20
	maxLibraryBlob  = 8 << 20
	maxCatalogBytes = 96 << 20
	blobBatch       = 4 << 20
)

// Library belongs to one job and one exact revision. No path or identifier
// supplied by a model participates in a Git or filesystem operation.
type Library struct {
	head      string
	repo      repository
	onDemand  int
	oversized int
	missing   int
	masked    int
	files     []*file
	byPath    map[string]*file
	limited   bool
}

func (l *Library) String() string            { return fmt.Sprintf("briefing: %d searchable files", len(l.files)) }
func (l *Library) GoString() string          { return l.String() }
func (l *Library) Len() int                  { return len(l.files) }
func (l *Library) Limited() bool             { return l.limited }
func (l *Library) Contains(name string) bool { return l.byPath[name] != nil }

// OnDemand counts files available by their screened Git identity outside
// the in-memory cache. Oversized counts files too large to screen safely.
func (l *Library) OnDemand() int  { return l.onDemand }
func (l *Library) Oversized() int { return l.oversized }
func (l *Library) Missing() int   { return l.missing }
func (l *Library) Masked() int    { return l.masked }

// OpenLibrary inspects the proposed revision. Priority controls memory
// residency. Project exclusions and file screening control access.
func OpenLibrary(ctx context.Context, dir, head string, priority []string, ignore func(string) bool) (*Library, error) {
	return OpenReviewLibrary(ctx, dir, head, priority, ignore, nil)
}

// OpenReviewLibrary can retain non-sensitive regions of unchanged source.
// Callers without a complete edit inventory must omit unchanged.
func OpenReviewLibrary(ctx context.Context, dir, head string, priority []string, ignore, unchanged func(string) bool) (*Library, error) {
	return openLibrary(ctx, dir, head, priority, ignore, unchanged, maxLibraryFiles, maxLibraryBytes)
}

func openLibrary(ctx context.Context, dir, head string, priority []string, ignore, unchanged func(string) bool, cacheFiles, cacheBytes int) (*Library, error) {
	head = strings.ToLower(head)
	g, err := openRepository(ctx, dir, head)
	if err != nil {
		return nil, err
	}
	l := &Library{head: head, repo: g, byPath: map[string]*file{}}
	var candidates []*file
	index := make(map[string]*file)
	metadata := maxCatalogBytes
	err = g.tree(ctx, head, func(entry []byte) error {
		meta, raw, ok := bytes.Cut(entry, []byte{'\t'})
		if !ok {
			return errGit
		}
		fields := strings.Fields(string(meta))
		if len(fields) != 4 || len(fields[2]) != len(head) || !objectID(fields[2]) {
			return errGit
		}
		if fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
			return nil
		}
		name := string(raw)
		if !SourceCandidate(name) || ignore != nil && ignore(name) {
			return nil
		}
		// ls-tree -l marks a missing object BAD. Keep the other
		// candidates, without falling back to a working tree.
		if fields[3] == "BAD" {
			l.limited = true
			l.missing++
			return nil
		}
		size, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || size < 0 || index[name] != nil {
			return errGit
		}
		if size > maxLibraryBlob {
			l.limited = true
			l.oversized++
			return nil
		}
		if size == 0 {
			return nil
		}
		// Account for names, IDs, pointers and map overhead before allocation.
		cost := 352 + len(name)
		if cost > metadata {
			l.limited = true
			return nil
		}
		metadata -= cost
		f := &file{name: name, id: fields[2], size: int(size)}
		index[name] = f
		candidates = append(candidates, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var selected []*file
	bodies := map[string]*file{}
	var aliases []*file
	selectFile := func(name string) {
		f := index[name]
		if f == nil {
			return
		}
		delete(index, name)
		if bodies[f.id] != nil {
			aliases = append(aliases, f)
			return
		}
		bodies[f.id] = f
		selected = append(selected, f)
	}
	for _, name := range priority {
		selectFile(name)
	}
	prioritizeGuides(priority, candidates, selectFile)
	for _, f := range candidates {
		selectFile(f.name)
	}
	// Paths were checked individually. Screen identical bytes once.
	// Don't retain an entire batch for one resident file.
	signatures := maxLibraryBytes
	for len(selected) > 0 {
		n, size := 0, 0
		for n < len(selected) && size < blobBatch && n < 4096 {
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
				if unchanged == nil {
					f.data = nil
					continue
				}
				f.data = maskedSource(f.name, f.data, unchanged(f.name))
				if f.data == nil {
					continue
				}
				f.masked = true
				l.masked++
			}
			if cacheFiles > 0 && f.size <= cacheBytes {
				cacheFiles--
				cacheBytes -= f.size
				f.data = bytes.Clone(f.data)
			} else {
				f.screened = sha256.Sum256(f.data)
				f.pages = pageFilter(f.data, signatures)
				signatures -= len(f.pages) * 8
				f.data = nil
				l.onDemand++
			}
			l.files = append(l.files, f)
			l.byPath[f.name] = f
		}
		selected = selected[n:]
	}
	for _, f := range aliases {
		ref := bodies[f.id]
		if l.byPath[ref.name] == nil || ref.masked {
			continue
		}
		if f.size != ref.size {
			return nil, errGit
		}
		f.pages, f.data, f.screened = ref.pages, ref.data, ref.screened
		if f.data == nil {
			l.onDemand++
		}
		l.files = append(l.files, f)
		l.byPath[f.name] = f
	}
	slices.SortFunc(l.files, func(a, b *file) int { return strings.Compare(a.name, b.name) })
	return l, ctx.Err()
}
