package briefing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"maps"
	"math/bits"
	"path"
	"slices"
)

// Record the presence of three-byte sequences. This is only a negative
// filter. A collision costs an object read and can never prove a match.
// Folding ASCII case also covers topic searches with an initial capital.
func gram(a, b, c byte) uint32 {
	return (uint32(a|32)<<16 | uint32(b|32)<<8 | uint32(c|32)) * 2654435761
}

func pageFilter(data []byte, budget int) []uint64 {
	if len(data) < 3 {
		return nil
	}
	// About one bit per input byte. Falling back to a scan for a file
	// always preserves the answer, even if indexing memory is exhausted.
	n := 1 << bits.Len(uint(min(len(data), 1<<20)/64))
	if n*8 > budget {
		return nil
	}
	w := make([]uint64, n)
	for i := 2; i < len(data); i++ {
		v := gram(data[i-2], data[i-1], data[i])
		w[int(v>>16)&(n-1)] |= uint64(1) << (v >> 10 & 63)
	}
	return w
}

func possible(pages []uint64, word string) bool {
	if len(pages) == 0 {
		return true
	}
	for i := 2; i < len(word); i++ {
		v := gram(word[i-2], word[i-1], word[i])
		if pages[int(v>>16)&(len(pages)-1)]&(uint64(1)<<(v>>10&63)) == 0 {
			return false
		}
	}
	return true
}

// Read only IDs from the screened tree. Do not translate a model's path
// into a Git argument. Use private copies so concurrent views cannot
// mutate the index or accidentally keep a batch of unrelated objects.
func (l *Library) readObjects(ctx context.Context, files []*file, use func(int, []byte)) error {
	var unique []*file
	// Copies and repeated matches can share a read. Validate every path
	// first, including ones that happen to have identical contents.
	rows := make(map[string][]int)
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if l.repo == "" || f == nil || l.byPath[f.name] != f || !objectID(f.id) || len(f.id) != len(l.head) || f.size < 1 || f.size > maxLibraryBlob {
			return errGit
		}
		if prior := rows[f.id]; len(prior) == 0 {
			unique = append(unique, f)
		} else if first := files[prior[0]]; f.size != first.size || f.masked != first.masked || f.screened != first.screened {
			return errGit
		}
		rows[f.id] = append(rows[f.id], i)
	}
	for len(unique) > 0 {
		batch := make([]*file, 0, min(512, len(unique)))
		for size := 0; len(unique) > 0 && size < blobBatch && len(batch) < 4096; {
			item := *unique[0]
			unique = unique[1:]
			batch = append(batch, &item)
			size += item.size
		}
		if err := l.repo.blobs(ctx, batch); err != nil {
			return err
		}
		for _, f := range batch {
			if f.masked {
				f.data = maskedSource(f.name, f.data, true)
				if f.data == nil {
					return errGit
				}
			}
			// Only return the exact text that passed the initial privacy check.
			if sha256.Sum256(f.data) != f.screened {
				return errGit
			}
			for _, i := range rows[f.id] {
				if err := ctx.Err(); err != nil {
					return err
				}
				use(i, f.data)
			}
		}
	}
	return ctx.Err()
}

// Scan the complete searchable set. Text borrowed by visit is valid
// only for scoring. Candidate lists hold the original metadata and offsets.
func (l *Library) scan(ctx context.Context, accept func(*file) bool, visit func(int, *file, []byte)) error {
	var positions []int
	var files []*file
	for i, f := range l.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !accept(f) {
			continue
		}
		if f.data != nil {
			visit(i, f, f.data)
			continue
		}
		positions = append(positions, i)
		files = append(files, f)
	}
	return l.readObjects(ctx, files, func(j int, data []byte) { visit(positions[j], files[j], data) })
}

// Keep at most one excerpt's reach on each side of a ranked location.
// This is enough for every smaller window, including a UTF-8 row near the
// end of a large file. Adjust absolute lines after discarding a prefix.
func (p *location) retain(data []byte) {
	if p.offset < 0 || p.offset >= len(data) {
		p.offset = -1
		return
	}
	begin := max(0, p.offset-maxExcerpt-1)
	end := min(len(data), p.offset+maxExcerpt+1)
	if begin != 0 {
		begin += bytes.IndexByte(data[begin:p.offset], '\n') + 1
	}
	// Discard a partial row at either edge. A single oversized line
	// cannot fit any prompt, even if its match is at the very end.
	if begin > 0 && data[begin-1] != '\n' {
		p.offset = -1
		return
	}
	if end < len(data) {
		last := bytes.LastIndexByte(data[p.offset:end], '\n')
		if last < 0 {
			p.offset = -1
			return
		}
		end = p.offset + last + 1
	}
	small := *p.f
	small.data = bytes.Clone(data[begin:end])
	small.pages = nil
	small.before = bytes.Count(data[:begin], []byte{'\n'})
	p.f = &small
	p.offset -= begin
}

// Only the highest ranked locations can be rendered or offered as
// follow-up suggestions. Hydrate after scoring across all files so a
// resident file never outranks a better match by virtue of Git order.
func (l *Library) hydrate(ctx context.Context, items []candidate) ([]candidate, error) {
	if l.onDemand == 0 {
		return items, nil
	}
	var files []*file
	var picks []*location
	// Every selection has at most maxOutputFiles records. Keep spare
	// candidates for overlapping ranges and lines that cannot fit.
	const coldLimit = maxOutputFiles + 2*MaxSuggestions
	for i := range items {
		p := &items[i].location
		if p.f.data != nil {
			continue
		}
		if len(files) == coldLimit {
			items = items[:i]
			break
		}
		files = append(files, p.f)
		picks = append(picks, p)
	}
	if err := l.readObjects(ctx, files, func(i int, b []byte) { picks[i].retain(b) }); err != nil {
		return nil, err
	}
	return items, nil
}

// Whole-file operations (finding the enclosing declaration, reading a
// specific test route or locating a peer edit) run before excerpt ranking.
// Keep this temporary view separate from the index shared by all passes.
func (l *Library) forFocus(ctx context.Context, focus Focus) (*Library, error) {
	if l.onDemand == 0 {
		return l, ctx.Err()
	}
	remaining := maxLibraryBytes / 2
	var selected []*file
	seen := map[string]bool{}
	add := func(name string) {
		if f := l.byPath[name]; f != nil && f.data == nil && !seen[name] && f.size <= remaining {
			remaining -= f.size
			seen[name] = true
			selected = append(selected, f)
		}
	}
	for _, target := range focus.Patch.Files {
		add(target.Path)
	}
	for _, edit := range focus.RelatedEdits {
		add(edit.Other.Path)
	}
	for _, route := range focus.TestRoutes {
		for _, name := range route {
			add(name)
		}
	}
	for _, target := range focus.Patch.Files {
		if !SourceCandidate(target.Path) {
			continue
		}
		for dir := path.Dir(target.Path); ; dir = path.Dir(dir) {
			for _, base := range guideNames {
				add(path.Join(dir, base))
			}
			if dir == "." {
				break
			}
		}
	}
	if len(selected) == 0 {
		return l, ctx.Err()
	}
	view := *l
	view.byPath = maps.Clone(l.byPath)
	err := l.readObjects(ctx, selected, func(i int, b []byte) {
		item := *selected[i]
		item.data = bytes.Clone(b)
		view.byPath[item.name] = &item
	})
	if err != nil {
		return nil, err
	}
	view.files = slices.Clone(l.files)
	for i, f := range view.files {
		if seen[f.name] {
			view.files[i] = view.byPath[f.name]
		}
	}
	return &view, nil
}
