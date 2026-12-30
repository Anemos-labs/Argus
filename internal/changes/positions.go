package changes

import (
	"bytes"
	"context"
	"errors"
	"strings"
)

// Position refers to a line in the base commit. Tracking adds no source,
// anchors or evidence to the review. Only verified text can yield a result.
type Position struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

type LineState struct {
	Status  string `json:"status"`
	Current int    `json:"current,omitempty"`
}

// ReadReviewAt compares the exact revisions used for a local review. It
// returns one result per requested location, preserving order and duplicates.
// A change to a line alone says nothing about whether a finding was fixed.
func ReadReviewAt(ctx context.Context, dir, base, head string, positions []Position) (Diff, []LineState, error) {
	if len(positions) == 0 || len(positions) > 100 {
		return Diff{}, nil, errors.New("changes: choose one to 100 review locations")
	}
	t := lineTracker{points: map[string][]int{}, wanted: positions, results: make([]LineState, len(positions))}
	for i, pos := range positions {
		if !validPath(pos.Path) || pos.Line < 1 {
			return Diff{}, nil, errors.New("changes: expected valid review locations")
		}
		t.points[pos.Path] = append(t.points[pos.Path], i)
		t.results[i].Status = "unknown"
	}
	d, err := read(ctx, dir, base, head, readOptions{pieces: true, tracker: &t})
	if err != nil {
		return Diff{}, nil, err
	}
	return d, t.results, nil
}

type lineTracker struct {
	points  map[string][]int
	wanted  []Position
	results []LineState
}

// Each hunk uses zero-based offsets. The current coordinate is meaningful
// only when the original line survives. Never guess a new line inside a
// replacement or follow a similarly named file after a deletion.
func (t *lineTracker) changed(name string, deleted bool, lines int, hunks []hunk) {
	for _, i := range t.points[name] {
		n := t.wanted[i].Line
		if n > lines {
			continue
		}
		if deleted {
			t.results[i].Status = "path_removed"
			continue
		}
		t.results[i] = relocate(n, hunks)
	}
}

func relocate(line int, hunks []hunk) LineState {
	shift := 0
	for _, h := range hunks {
		if line <= h.old {
			break
		}
		if line <= h.old+h.removed {
			if h.added == 0 {
				return LineState{Status: "line_removed"}
			}
			return LineState{Status: "edited"}
		}
		shift = h.new + h.added - h.old - h.removed
	}
	if shift != 0 {
		return LineState{Status: "shifted", Current: line + shift}
	}
	return LineState{Status: "unchanged", Current: line}
}

// An absent diff entry need not be a valid location. Validate unchanged
// lines against regular tracked blobs. Paths from the plan never enter
// commands. Only complete inventories can prove that a file was unchanged.
func (t *lineTracker) verifyUnchanged(g git, base string, edits []change) error {
	for _, c := range edits {
		if c.old != c.new || !c.regular() || c.gitlink() {
			delete(t.points, c.path)
		}
	}
	if len(t.points) == 0 {
		return nil
	}
	tree, err := g.read("", 20<<20, "ls-tree", "--full-tree", "-r", "-z", base, "--")
	if errors.Is(err, errLarge) {
		return nil
	}
	if err != nil {
		return err
	}
	var ids []string
	matches := map[string][]int{}
	for len(tree) > 0 {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		row, rest, ok := bytes.Cut(tree, []byte{0})
		meta, path, tab := bytes.Cut(row, []byte{'\t'})
		if !ok || !tab {
			return errGit
		}
		tree = rest
		indexes := t.points[string(path)]
		if len(indexes) == 0 {
			continue
		}
		fields := strings.Fields(string(meta))
		if len(fields) != 3 || !validID(fields[2]) || len(fields[2]) != len(base) {
			return errGit
		}
		if fields[1] != "blob" || fields[0] != "100644" && fields[0] != "100755" {
			continue
		}
		id := fields[2]
		if matches[id] == nil {
			ids = append(ids, id)
		}
		matches[id] = append(matches[id], indexes...)
	}
	sizes, err := g.blobSizes(ids)
	if err != nil {
		return err
	}
	data, err := g.readBlobs(ids, sizes, maxBlob, maxTotal)
	if err != nil {
		return err
	}
	for _, id := range ids {
		raw, ok := data[id]
		if !ok || !text(raw) {
			continue
		}
		n := lineCount(raw)
		for _, i := range matches[id] {
			if line := t.wanted[i].Line; line <= n {
				t.results[i] = LineState{Status: "unchanged", Current: line}
			}
		}
	}
	return g.ctx.Err()
}
