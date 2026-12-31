package codemap

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxTreeBytes   = 32 << 20
	maxTreeEntries = 150_000
	maxFileBytes   = 384 << 10
	maxPathBytes   = 320
)

var (
	errObject = errors.New("codemap: invalid or missing Git object")
	errTree   = errors.New("codemap: Git tree exceeds metadata limit")
)

// git reads objects only from a service-created clone. Never let a name from a
// source file become a command argument, a revision expression or a local path.
type git struct{ dir string }

func openGit(dir string) (git, error) {
	if dir == "" {
		return git{}, errors.New("codemap: missing checkout")
	}
	d, err := filepath.Abs(dir)
	if err != nil {
		return git{}, err
	}
	d, err = filepath.EvalSymlinks(d)
	if err != nil {
		return git{}, err
	}
	// The reviewer's clones are standalone. Do not discover parent repos or
	// accept .git indirections into unrelated worktrees.
	if fi, err := os.Lstat(filepath.Join(d, ".git")); err != nil || !fi.IsDir() {
		return git{}, errors.New("codemap: expected a standalone clone")
	}
	return git{dir: d}, nil
}

func isOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	var b [32]byte
	_, err := hex.Decode(b[:], []byte(s))
	return err == nil
}

// Keep Git's input, output and environment separate from both agent processes
// and the authenticated fetch. No checkout, external diff, filters or hooks.
func (g git) read(ctx context.Context, input string, fn func(*bufio.Reader) error, args ...string) error {
	args = append([]string{
		"--git-dir=.git", "--no-replace-objects", "--no-pager",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false", "-c", "protocol.allow=never",
	}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = g.dir
	cmd.Env = []string{
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C",
	}
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(out, 64<<10)
	err = fn(r)
	if err == nil {
		if _, e := r.ReadByte(); e != io.EOF {
			err = errObject
		}
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
	wait := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if wait != nil {
		return errObject
	}
	return nil
}

func (g git) commits(ctx context.Context, ids []string) error {
	return g.read(ctx, strings.Join(ids, "\n")+"\n", func(r *bufio.Reader) error {
		for _, id := range ids {
			line, err := r.ReadSlice('\n')
			if err != nil || string(line) != id+" commit\n" {
				return errObject
			}
		}
		return nil
	}, "cat-file", "--batch-check=%(objectname) %(objecttype)")
}

type entry struct {
	path, oid string // empty oid means removed or not a regular file
}

func safePath(s string) bool {
	if s == "" || len(s) > maxPathBytes || !utf8.ValidString(s) || strings.HasPrefix(s, "/") {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) || r == '\\' {
			return false
		}
	}
	for segment := range strings.SplitSeq(s, "/") {
		if segment == "." || segment == ".." || segment == "" {
			return false
		}
	}
	return true
}

type tree struct {
	files          []entry
	selected       bool // baseline entries already filtered in Git path order
	skipped, total int
}

// Failure explains an indexing problem without exposing paths, Git errors
// or cache contents. The repository may still have been fetched in full.
func Failure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "The review ran out of time while mapping dependencies."
	case errors.Is(err, errTree):
		return "The list of Git paths exceeded the dependency map limits."
	case errors.Is(err, errObject):
		return "Git returned missing or invalid data while mapping dependencies."
	}
	return "Could not build a verified dependency map."
}

// tree reads only tree metadata. On PRs diff-tree gives additions, modifications,
// mode changes and deletions. A rename is a deletion and an addition, so both
// old callers and new import paths are considered.
func (g git) tree(ctx context.Context, base, head string) (tree, error) {
	args := []string{"ls-tree", "--full-tree", "-rz", base}
	diff := head != ""
	if diff {
		args = []string{"diff-tree", "-r", "--raw", "-z", "--no-abbrev", "--no-commit-id",
			"--no-ext-diff", "--no-textconv", "--no-renames", base, head, "--"}
	}
	var t tree
	var selection mapInputs
	err := g.read(ctx, "", func(r *bufio.Reader) error {
		size := 0
		next := func() (string, error) {
			b, err := r.ReadSlice(0)
			size += len(b)
			if err == bufio.ErrBufferFull || diff && size > maxTreeBytes {
				return "", errTree
			}
			if err != nil {
				if len(b) > 0 {
					return "", errObject
				}
				return "", err
			}
			return string(b[:len(b)-1]), nil
		}
		for {
			line, err := next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			t.total++
			if diff && t.total > maxTreeEntries {
				return errTree
			}
			var name, mode, id string
			if diff {
				// :oldmode newmode oldid newid status NUL path NUL
				h := strings.Fields(line)
				if len(h) != 5 || !strings.HasPrefix(h[0], ":") || len(h[4]) != 1 {
					return errObject
				}
				mode, id = h[1], h[3]
				name, err = next()
				if err == errTree {
					return errTree
				}
				if err != nil {
					return errObject
				}
			} else {
				meta, p, ok := strings.Cut(line, "\t")
				h := strings.Fields(meta)
				if !ok || len(h) != 3 {
					return errObject
				}
				mode, id, name = h[0], h[2], p
			}
			if !isOID(id) {
				return errObject
			}
			if !safePath(name) {
				t.skipped++
				continue
			}
			if mode != "100644" && mode != "100755" {
				if mode != "000000" && language(name) != "" {
					t.skipped++
				}
				id = ""
			}
			if diff {
				t.files = append(t.files, entry{name, id})
			} else {
				// Git traverses a full tree in path order. Count omissions as
				// we go instead of retaining the entire list until parsing.
				selection.add(entry{name, id})
			}
		}
	}, args...)
	if !diff {
		t.files, t.skipped = selection.entries(t.skipped)
		t.selected = true
	}
	return t, err
}

// batch reads blob sizes before requesting contents, so an oversized or
// compressed blob is rejected without having to drain its full representation.
func (g git) batch(ctx context.Context, ids []string, contents bool, visit func(string, int64, []byte) error) error {
	if len(ids) == 0 {
		return nil
	}
	mode := "--batch-check"
	if contents {
		mode = "--batch"
	}
	return g.read(ctx, strings.Join(ids, "\n")+"\n", func(r *bufio.Reader) error {
		var data []byte
		for _, id := range ids {
			h, err := r.ReadSlice('\n')
			if err != nil {
				return errObject
			}
			// A well-formed missing record consumes exactly one request.
			// Short reads, wrong IDs and malformed replies still fail.
			if string(h) == id+" missing\n" {
				if err := visit(id, -1, nil); err != nil {
					return err
				}
				continue
			}
			f := strings.Fields(string(h))
			if len(f) != 3 || f[0] != id || f[1] != "blob" {
				return errObject
			}
			n, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil || n < 0 {
				return errObject
			}
			if contents {
				if n > maxFileBytes {
					return errObject
				}
				if int64(cap(data)) < n {
					data = make([]byte, n)
				}
				data = data[:n]
				if _, err := io.ReadFull(r, data); err != nil {
					return errObject
				}
				if b, err := r.ReadByte(); err != nil || b != '\n' {
					return errObject
				}
			}
			if err := visit(id, n, data); err != nil {
				return err
			}
		}
		return nil
	}, "cat-file", mode)
}
