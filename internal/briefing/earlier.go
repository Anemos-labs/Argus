package briefing

import (
	"context"
	"fmt"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

const (
	maxEarlierFiles = 64
	maxAncestors    = 64
	maxEarlierBytes = 8 << 20
	maxEarlierBlob  = 512 << 10
)

// Earlier contains only the closest distinct version before the merge
// base. It is never indexed for a model's searches across the PR revision.
type Earlier struct {
	files   map[string]*file
	limited bool
}

func (p *Earlier) Limited() bool    { return p.limited }
func (p *Earlier) String() string   { return fmt.Sprintf("briefing: %d earlier files", len(p.files)) }
func (p *Earlier) GoString() string { return p.String() }

// Before follows only first parents. A rename, deletion, type change or
// excluded file ends a path's history. Only the review service can supply
// target paths, from the admitted diff. No author, message or ref is read.
func (l *Library) Before(ctx context.Context, dir, base string, targets []string) (*Earlier, error) {
	p := &Earlier{files: make(map[string]*file)}
	var names []string
	seen := map[string]bool{}
	for _, name := range targets {
		if !l.Contains(name) || l.byPath[name].masked || seen[name] {
			continue
		}
		if len(names) == maxEarlierFiles {
			p.limited = true
			break
		}
		names = append(names, name)
		seen[name] = true
	}
	if len(names) == 0 {
		return p, ctx.Err()
	}
	g, err := openRepository(ctx, dir, base)
	if err != nil {
		return nil, err
	}
	if _, err = g.read(ctx, "", 0, "merge-base", "--is-ancestor", base, l.head); err != nil {
		return nil, err
	}
	// Limit the actual ancestry walk. Path-limited rev-list -n counts
	// matches and may still visit every commit in a large repository.
	list, err := g.read(ctx, "", (maxAncestors+2)*65, "rev-list", "--first-parent", fmt.Sprintf("--max-count=%d", maxAncestors+2), base, "--")
	if err != nil {
		return nil, err
	}
	commits := strings.Fields(string(list))
	if len(commits) == 0 || commits[0] != base {
		return nil, errGit
	}
	baseline := map[string]*file{}
	var blobs []*file
	left := maxEarlierBytes
	for level, id := range commits {
		if len(names) == 0 {
			break
		}
		if level > maxAncestors {
			p.limited = true
			break
		}
		if !objectID(id) || len(id) != len(base) {
			return nil, errGit
		}
		rows := make([]file, len(names))
		for i, name := range names {
			rows[i].name = name
		}
		if err := g.describe(ctx, id, rows); err != nil {
			return nil, err
		}
		names = names[:0]
		for i := range rows {
			f := &rows[i]
			if f.size < 1 {
				continue
			}
			if f.size > maxEarlierBlob {
				p.limited = true
				continue
			}
			if level == 0 {
				baseline[f.name] = f
				names = append(names, f.name)
				continue
			}
			original := baseline[f.name]
			if f.id == original.id {
				names = append(names, f.name)
				continue
			}
			if f.id == l.byPath[f.name].id {
				continue
			}
			if cost := original.size + f.size; cost <= left {
				left -= cost
				blobs = append(blobs, original, f)
			} else {
				p.limited = true
			}
		}
	}
	if err := g.blobs(ctx, blobs); err != nil {
		return nil, err
	}
	for i := 0; i < len(blobs); i += 2 {
		original, old := blobs[i], blobs[i+1]
		if safeText(original.data) && safeText(old.data) {
			p.files[old.name] = old
		}
	}
	return p, ctx.Err()
}

func (p *Earlier) Excerpts(d changes.Diff, prior []Span, budget int) Selection {
	if d.OmitExcerpts || d.Partial || d.Truncated || budget <= 0 {
		return Selection{}
	}
	b := selectionBuilder{limit: min(4096, budget), prior: prior}
	for _, f := range d.Files {
		old := p.files[f.Path]
		if old == nil || len(f.Lines) == 0 {
			continue
		}
		if len(b.spans)+len(prior) >= maxOutputFiles {
			b.limited = true
			break
		}
		offset := lineOffset(old.data, f.Lines[0][0])
		if offset < 0 {
			offset = len(old.data) - 1
		}
		b.add(location{f: old, kind: "earlier", offset: offset, revision: "before_merge_base"}, 2048)
	}
	return b.selection()
}
