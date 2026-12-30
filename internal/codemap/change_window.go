package codemap

import (
	"bufio"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A merge counts once, against its first parent. Broad changes like
// formatting sweeps cannot establish or dilute a relationship. Count all
// changed paths for that cutoff, even ones outside the source map.
const (
	// HistoryLimit is the maximum number of first-parent comparisons.
	HistoryLimit   = 64
	broadLimit     = 32
	minShared      = 3
	maxRecentPairs = HistoryLimit * broadLimit * (broadLimit - 1) / 2 / minShared
)

// Store only aggregate counts indexed by the existing sorted baseline.
// The window has no older file names, commits, timestamps or authors.
type changeWindow struct {
	Compared int      `json:"compared"`
	Broad    int      `json:"broad"`
	Edits    []int    `json:"edits"`
	Pairs    [][3]int `json:"pairs,omitempty"` // smaller index, larger index, joint edits
}

// Use only objects already available to the caller. No fetch, rename
// detection, text conversion, commit messages, patches or worktree reads.
// A shallow history, resource limit or Git error must not fail a review.
func (g git) recent(ctx context.Context, base string, paths []string) *changeWindow {
	if !isOID(base) || len(paths) == 0 || len(paths) > maxFiles {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var list []byte
	err := g.read(ctx, "", func(r *bufio.Reader) error {
		var err error
		list, err = io.ReadAll(io.LimitReader(r, 8192))
		return err
	}, "rev-list", "--first-parent", "--max-count="+strconv.Itoa(HistoryLimit+1), base, "--")
	if err != nil {
		return nil
	}
	return g.recentCommits(ctx, base, list, paths)
}

func (g git) recentCommits(ctx context.Context, base string, list []byte, paths []string) *changeWindow {
	if len(list) > 8192 || len(paths) == 0 || len(paths) > maxFiles {
		return nil
	}
	commits := strings.Split(strings.TrimSuffix(string(list), "\n"), "\n")
	if len(commits) < 2 || len(commits) > HistoryLimit+1 || commits[0] != base {
		return nil
	}
	for _, id := range commits {
		if len(id) != len(base) || !isOID(id) {
			return nil
		}
	}
	var input strings.Builder
	for i, id := range commits[1:] {
		input.WriteString(commits[i] + " " + id + "\n")
	}
	var result *changeWindow
	err := g.read(ctx, input.String(), func(r *bufio.Reader) error {
		var err error
		result, err = readWindow(ctx, r, commits[:len(commits)-1], paths)
		return err
	}, "diff-tree", "--stdin", "--always", "-r", "--raw", "-z", "--no-abbrev", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none")
	if err != nil {
		return nil
	}
	return result
}

// diff-tree --stdin --always emits a NUL-terminated ID even for an empty
// commit. A raw record is followed by exactly one NUL-terminated path.
// Consume both together, so even a filename resembling an ID stays a path.
func readWindow(ctx context.Context, r *bufio.Reader, expected, paths []string) (*changeWindow, error) {
	if len(expected) == 0 || len(expected) > HistoryLimit {
		return nil, errObject
	}
	index := make(map[string]int, len(paths))
	for i, p := range paths {
		index[p] = i
	}
	out := &changeWindow{Edits: make([]int, len(paths))}
	pairs := map[[2]int]int{}
	size, entries, total := 0, 0, 0
	next := func() (string, error) {
		b, err := r.ReadSlice(0)
		size += len(b)
		if size > maxTreeBytes || err == bufio.ErrBufferFull {
			return "", errTree
		}
		if err != nil {
			if len(b) != 0 {
				return "", errObject
			}
			return "", err
		}
		return string(b[:len(b)-1]), nil
	}
	var touched []int
	finish := func() {
		if total > broadLimit {
			out.Broad++
		} else {
			slices.Sort(touched)
			touched = slices.Compact(touched)
			for i, a := range touched {
				out.Edits[a]++
				for _, b := range touched[i+1:] {
					pairs[[2]int{a, b}]++
				}
			}
		}
		total, touched = 0, touched[:0]
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := next()
		if err == io.EOF {
			if out.Compared != len(expected) {
				return nil, errObject
			}
			finish()
			break
		}
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(row, ":") {
			if out.Compared == len(expected) || row != expected[out.Compared] {
				return nil, errObject
			}
			if out.Compared > 0 {
				finish()
			}
			out.Compared++
			continue
		}
		entries++
		total++
		if entries > maxTreeEntries {
			return nil, errTree
		}
		parts := strings.Fields(row)
		if out.Compared == 0 || len(parts) != 5 || len(parts[4]) != 1 || !strings.Contains("AMDT", parts[4]) ||
			!isOID(parts[2]) || !isOID(parts[3]) {
			return nil, errObject
		}
		name, err := next()
		if err != nil || name == "" {
			return nil, errObject
		}
		i, ok := index[name]
		if !ok {
			continue
		}
		// Walk newest to oldest. Stop at the current incarnation's
		// creation or type change, including inside broad commits.
		if parts[4] != "M" {
			delete(index, name)
		}
		if total <= broadLimit && parts[2] != parts[3] && (parts[1] == "100644" || parts[1] == "100755") {
			touched = append(touched, i)
		}
	}
	for p, n := range pairs {
		if n >= minShared {
			out.Pairs = append(out.Pairs, [3]int{p[0], p[1], n})
		}
	}
	slices.SortFunc(out.Pairs, func(a, b [3]int) int { return slices.Compare(a[:2], b[:2]) })
	return out, nil
}

// Reject stale or malformed optional metadata without losing the graph.
func (w *changeWindow) valid(n int) bool {
	if w == nil || w.Compared < 1 || w.Compared > HistoryLimit || w.Broad < 0 || w.Broad > w.Compared || len(w.Edits) != n || len(w.Pairs) > maxRecentPairs {
		return false
	}
	total := 0
	for _, count := range w.Edits {
		if count < 0 || count > w.Compared-w.Broad {
			return false
		}
		total += count
	}
	if total > (w.Compared-w.Broad)*broadLimit {
		return false
	}
	for i, p := range w.Pairs {
		a, b, k := p[0], p[1], p[2]
		if a < 0 || a >= b || b >= n || k < minShared || k > min(w.Edits[a], w.Edits[b]) ||
			w.Edits[a]+w.Edits[b]-k > w.Compared-w.Broad ||
			i > 0 && slices.Compare(w.Pairs[i-1][:2], p[:2]) >= 0 {
			return false
		}
	}
	return true
}
