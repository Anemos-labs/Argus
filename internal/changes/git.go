package changes

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxFiles    = 512
	maxMetadata = 2 << 20
	maxBlob     = 2 << 20
	maxTotal    = 16 << 20
)

var (
	errGit   = errors.New("changes: cannot read Git objects")
	errLarge = errors.New("changes: Git output exceeds limit")
)

type git struct {
	ctx context.Context
	dir string
}

func validID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	var buf [32]byte
	_, err := hex.Decode(buf[:], []byte(id))
	return err == nil
}

func openGit(ctx context.Context, dir, base, head string) (git, error) {
	if dir == "" || !validID(base) || !validID(head) || len(base) != len(head) {
		return git{}, errors.New("changes: expected checkout and full commit IDs")
	}
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil || !info.IsDir() {
		return git{}, errors.New("changes: expected standalone clone")
	}
	g := git{ctx, filepath.Join(dir, ".git")}
	got, err := g.read(base+"\n"+head+"\n", 256, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return git{}, err
	}
	if string(got) != base+" commit\n"+head+" commit\n" {
		return git{}, errors.New("changes: missing commit")
	}
	return g, nil
}

// Commands receive only fixed flags and full object IDs. Worktree files,
// repository paths, global settings and authentication never become arguments.
func (g git) read(input string, limit int, args ...string) ([]byte, error) {
	if err := g.ctx.Err(); err != nil {
		return nil, err
	}
	// Run from the Git directory as a bare repository. Untracked files or
	// attributes in the agent-visible checkout cannot affect these reads.
	flags := []string{"--git-dir=.", "--no-pager", "--no-replace-objects", "-c", "core.bare=true",
		"-c", "protocol.allow=never", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false", "-c", "core.attributesFile=" + os.DevNull}
	cmd := exec.CommandContext(g.ctx, "git", append(flags, args...)...)
	cmd.Dir = g.dir
	cmd.Env = []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = time.Second
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		if g.ctx.Err() != nil {
			return nil, g.ctx.Err()
		}
		return nil, errGit
	}
	data, readErr := io.ReadAll(io.LimitReader(pipe, int64(limit)+1))
	if readErr != nil || len(data) > limit {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if err := g.ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errLarge
	}
	if readErr != nil || waitErr != nil {
		return nil, errGit
	}
	return data, nil
}

type change struct {
	path, old, new, oldMode, newMode string
	moved                            bool
}

func validPath(path string) bool {
	if len(path) > 1024 || !utf8.ValidString(path) || strings.Contains(path, "\\") {
		return false
	}
	for _, r := range path {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

func (g git) list(base, head string) ([]change, bool, error) {
	return g.listMatching(base, head, maxFiles, nil)
}

// Filter valid Git paths before the count limit. A large unrelated edit
// should not hide a matching path later in the tree.
func (g git) listMatching(base, head string, limit int, selectPath func(string) bool) ([]change, bool, error) {
	data, err := g.read("", maxMetadata, "diff-tree", "-r", "--no-commit-id", "--raw", "--no-abbrev", "-z",
		"--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", base, head, "--")
	if errors.Is(err, errLarge) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	var changes []change
	deleted := map[string]bool{}
	partial := false
	for len(data) > 0 {
		if err := g.ctx.Err(); err != nil {
			return nil, false, err
		}
		meta, rest, ok := bytes.Cut(data, []byte{0})
		name, rest, ok2 := bytes.Cut(rest, []byte{0})
		fields := strings.Fields(string(meta))
		if !ok || !ok2 || len(fields) != 5 || !strings.HasPrefix(fields[0], ":") ||
			!validID(fields[2]) || !validID(fields[3]) || len(fields[2]) != len(base) || len(fields[3]) != len(base) {
			return nil, false, errGit
		}
		data = rest
		c := change{path: string(name), old: fields[2], new: fields[3], oldMode: fields[0][1:], newMode: fields[1]}
		if c.oldMode == "000000" {
			c.old = ""
		}
		if c.newMode == "000000" {
			c.new = ""
			// Include deletions outside the report's path and count limits
			// when ruling out pure renames of a selected file.
			if c.regular() {
				deleted[c.old] = true
			}
		}
		if !validPath(c.path) {
			partial = true
			continue
		}
		if selectPath != nil && !selectPath(c.path) {
			continue
		}
		if len(changes) >= limit {
			partial = true
			continue
		}
		changes = append(changes, c)
	}
	for i := range changes {
		c := &changes[i]
		c.moved = c.old == "" && deleted[c.new]
	}
	return changes, partial, nil
}

func (c change) regular() bool {
	for _, m := range []string{c.oldMode, c.newMode} {
		if m != "000000" && m != "100644" && m != "100755" {
			return false
		}
	}
	return true
}

// Inspect unique regular blobs without expanding them. Line anchors skip
// permission-only edits, but whole-file snapshots include both sides.
func blobIDs(changes []change, includeModeOnly bool) []string {
	ids := make([]string, 0, len(changes)*2)
	seen := map[string]bool{"": true}
	for _, c := range changes {
		if !c.regular() || !includeModeOnly && c.old == c.new {
			continue
		}
		for _, id := range []string{c.old, c.new} {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (g git) blobSizes(ids []string) (map[string]int, error) {
	sizes := map[string]int{"": 0}
	if len(ids) == 0 {
		return sizes, nil
	}
	info, err := g.read(strings.Join(ids, "\n")+"\n", maxMetadata, "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		row, rest, ok := bytes.Cut(info, []byte{'\n'})
		info = rest
		f := strings.Fields(string(row))
		if !ok || len(f) != 3 || f[0] != id || f[1] != "blob" {
			return nil, errGit
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 {
			return nil, errGit
		}
		sizes[id] = n
	}
	if len(info) != 0 {
		return nil, errGit
	}
	return sizes, nil
}

// Ask for sizes first, before expanding any blobs. Unavailable entries are
// reported as partial and never gain line anchors.
func (g git) blobs(changes []change) (map[string][]byte, error) {
	ids := blobIDs(changes, false)
	sizes, err := g.blobSizes(ids)
	if err != nil {
		return nil, err
	}
	return g.readBlobs(ids, sizes, maxBlob, maxTotal)
}

func (g git) readBlobs(ids []string, sizes map[string]int, limit, budget int) (map[string][]byte, error) {
	var total int
	var selected []string
	for _, id := range ids {
		n, ok := sizes[id]
		if !ok || n > limit || n > budget-total {
			continue
		}
		total += n
		selected = append(selected, id)
	}
	result := map[string][]byte{"": nil}
	if len(selected) == 0 {
		return result, nil
	}
	data, err := g.read(strings.Join(selected, "\n")+"\n", total+128*len(selected), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for _, id := range selected {
		n := sizes[id]
		row, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(row) != fmt.Sprintf("%s blob %d", id, n) || len(rest) <= n || rest[n] != '\n' {
			return nil, errGit
		}
		result[id] = rest[:n:n]
		data = rest[n+1:]
	}
	if len(data) != 0 {
		return nil, errGit
	}
	return result, nil
}
