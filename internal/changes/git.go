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
	maxMetadata = 2 << 20
	maxBlob     = 2 << 20
	maxTotal    = 16 << 20
	gitlinkMode = "160000"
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

// Retain the need for a submodule check without retaining any omitted paths.
type omissions struct {
	partial, gitlink bool
}

func (g git) list(base, head string) ([]change, omissions, error) {
	return g.listMatching(base, head, nil)
}

// The metadata byte budget bounds the whole inventory. Retain every safe
// matching path, including entries late in a large change.
func (g git) listMatching(base, head string, selectPath func(string) bool) ([]change, omissions, error) {
	data, err := g.read("", maxMetadata, "diff-tree", "-r", "--no-commit-id", "--raw", "--no-abbrev", "-z",
		"--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", base, head, "--")
	if errors.Is(err, errLarge) {
		return nil, omissions{partial: true}, nil
	}
	if err != nil {
		return nil, omissions{}, err
	}
	var changes []change
	deleted := map[string]bool{}
	var skipped omissions
	for len(data) > 0 {
		if err := g.ctx.Err(); err != nil {
			return nil, omissions{}, err
		}
		meta, rest, ok := bytes.Cut(data, []byte{0})
		name, rest, ok2 := bytes.Cut(rest, []byte{0})
		fields := strings.Fields(string(meta))
		if !ok || !ok2 || len(fields) != 5 || !strings.HasPrefix(fields[0], ":") ||
			!validID(fields[2]) || !validID(fields[3]) || len(fields[2]) != len(base) || len(fields[3]) != len(base) {
			return nil, omissions{}, errGit
		}
		data = rest
		c := change{path: string(name), old: fields[2], new: fields[3], oldMode: fields[0][1:], newMode: fields[1]}
		if c.oldMode == gitlinkMode && strings.Trim(c.old, "0") == "" ||
			c.newMode == gitlinkMode && strings.Trim(c.new, "0") == "" {
			return nil, omissions{}, errGit
		}
		if c.oldMode == "000000" {
			c.old = ""
		}
		if c.newMode == "000000" {
			c.new = ""
		}
		// Include unselected deletions and regular files replaced by
		// pointers when ruling out pure source moves.
		if src := c.source(); src.old != "" && src.new == "" && src.regular() {
			deleted[src.old] = true
		}
		valid := validPath(c.path)
		if valid && selectPath != nil && !selectPath(c.path) {
			continue
		}
		if !valid {
			skipped.partial = true
			skipped.gitlink = skipped.gitlink || c.gitlink()
			continue
		}
		changes = append(changes, c)
	}
	for i := range changes {
		c := &changes[i]
		src := c.source()
		c.moved = src.old == "" && deleted[src.new]
	}
	return changes, skipped, nil
}

func (c change) gitlink() bool {
	return c.oldMode == gitlinkMode || c.newMode == gitlinkMode
}

// A gitlink records an external commit ID, never a blob in this repository.
// Keep a regular file on the opposite side of a type change reviewable.
func (c change) source() change {
	if c.oldMode == gitlinkMode {
		c.old, c.oldMode = "", "000000"
	}
	if c.newMode == gitlinkMode {
		c.new, c.newMode = "", "000000"
	}
	return c
}

func (c change) regular() bool {
	for _, m := range []string{c.oldMode, c.newMode} {
		if m != "000000" && m != "100644" && m != "100755" {
			return false
		}
	}
	return true
}

// Text diffs cover regular source on either side of a gitlink transition.
// Snapshots require regular pairs and include permission-only changes.
func blobIDs(changes []change, snapshots bool) []string {
	ids := make([]string, 0, len(changes)*2)
	seen := map[string]bool{"": true}
	for _, c := range changes {
		if !snapshots {
			c = c.source()
		}
		if !c.regular() || !snapshots && c.old == c.new {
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
	return g.inspectSizes(ids, false)
}

func (g git) inspectSizes(ids []string, allowMissing bool) (map[string]int, error) {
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
		if allowMissing && ok && string(row) == id+" missing" {
			continue
		}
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

func (g git) readBlobs(ids []string, sizes map[string]int, limit, budget int) (map[string][]byte, error) {
	return g.inspectBlobs(ids, sizes, limit, budget, false)
}

func (g git) inspectBlobs(ids []string, sizes map[string]int, limit, budget int, allowMissing bool) (map[string][]byte, error) {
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
		if allowMissing && ok && string(row) == id+" missing" {
			data = rest
			continue
		}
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
