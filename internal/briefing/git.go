package briefing

import (
	"bufio"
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
)

const (
	maxBlob = 24 << 10
	maxTree = 128 << 10
	maxRead = 512 << 10
)

var errGit = errors.New("briefing: could not verify selected Git objects")
var errLimit = errors.New("briefing: Git output exceeds limit")

func objectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	var decoded [32]byte
	_, err := hex.Decode(decoded[:], []byte(s))
	return err == nil
}

type repository string

// Work directly in the service clone's Git directory. Checkout files, global
// configuration, credential helpers and external transports are unnecessary.
func (g repository) command(ctx context.Context, input string, args ...string) *exec.Cmd {
	flags := []string{"--git-dir=.", "--literal-pathspecs", "--no-pager", "--no-replace-objects",
		"-c", "core.bare=true", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.allow=never"}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = string(g)
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALLOW_PROTOCOL=",
		"GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_ATTR_NOSYSTEM=1", "LC_ALL=C"}
	cmd.Stdin = strings.NewReader(input)
	cmd.WaitDelay = time.Second
	return cmd
}

// Consume complete records without buffering a large tree or dropping
// the entire index when generated assets fill the first pages.
func (g repository) tree(ctx context.Context, head string, visit func([]byte) error) error {
	cmd := g.command(ctx, "", "ls-tree", "-r", "--full-tree", "-l", "-z", head, "--")
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return errors.Join(ctx.Err(), errGit)
	}
	scanner := bufio.NewScanner(pipe)
	scanner.Split(func(b []byte, eof bool) (int, []byte, error) {
		if pos := bytes.IndexByte(b, 0); pos >= 0 {
			return pos + 1, b[:pos], nil
		}
		if eof && len(b) > 0 {
			return 0, nil, errGit
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			break
		}
		if err = visit(scanner.Bytes()); err != nil {
			break
		}
	}
	if scanner.Err() != nil {
		err = errGit
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if waitErr != nil {
		return errGit
	}
	return nil
}

func (g repository) read(ctx context.Context, input string, limit int, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := g.command(ctx, input, args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errGit
	}
	data, readErr := io.ReadAll(io.LimitReader(pipe, int64(limit)+1))
	if readErr != nil || len(data) > limit {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(data) > limit {
		return nil, errLimit
	}
	if readErr != nil || waitErr != nil {
		return nil, errGit
	}
	return data, nil
}

func openRepository(ctx context.Context, dir, head string) (repository, error) {
	if dir == "" || !objectID(head) {
		return "", errGit
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", errGit
	}
	gitDir := filepath.Join(root, ".git")
	for _, p := range []string{root, gitDir, filepath.Join(gitDir, "objects")} {
		if info, err := os.Lstat(p); err != nil || !info.IsDir() {
			return "", errGit
		}
	}
	g := repository(gitDir)
	info, err := g.read(ctx, head+"\n", 128, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return "", err
	}
	if string(info) != head+" commit\n" {
		return "", errGit
	}
	return g, nil
}

func load(ctx context.Context, req Request, files []file) error {
	head := req.Head
	g, err := openRepository(ctx, req.Dir, head)
	if err != nil {
		return err
	}
	if err := g.describe(ctx, head, files); err != nil {
		return err
	}
	return g.contents(ctx, files, req.MaxBytes)
}

func (g repository) describe(ctx context.Context, head string, files []file) error {
	if len(files) == 0 {
		return nil
	}
	// Request literal names only. No recursive tree walk or globs. Git
	// supplies the mode and uncompressed size before any blob is requested.
	args := []string{"ls-tree", "--full-tree", "-z", "-l", head, "--"}
	wanted := make(map[string]*file, len(files))
	for i := range files {
		f := &files[i]
		args = append(args, f.name)
		wanted[f.name] = f
	}
	tree, err := g.read(ctx, "", maxTree, args...)
	if err != nil {
		return err
	}
	for len(tree) > 0 {
		record, tail, ok := bytes.Cut(tree, []byte{0})
		if !ok {
			return errGit
		}
		tree = tail
		meta, name, ok := bytes.Cut(record, []byte{'\t'})
		if !ok {
			return errGit
		}
		f := wanted[string(name)]
		if f == nil {
			continue
		}
		fields := strings.Fields(string(meta))
		if f.id != "" || len(fields) != 4 || !objectID(fields[2]) || len(fields[2]) != len(head) {
			return errGit
		}
		f.id = fields[2]
		if fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			continue
		}
		size, err := strconv.Atoi(fields[3])
		if err != nil || size < 0 {
			return errGit
		}
		f.size = size
	}
	return nil
}

func (g repository) contents(ctx context.Context, files []file, budget int) error {
	// Separate read limits protect the smaller groups even if every changed
	// source file is large. Count repeated IDs as well as unique blobs.
	// Limit read amplification for small prompts. Always allow two maximum
	// size files per group so an unsuitable first file has an alternative.
	primary := min(maxRead/2, max(2*maxBlob, 12*budget))
	secondary := min(maxRead/4, max(2*maxBlob, 6*budget))
	left := [3]int{primary, secondary, secondary}
	var selected []*file
	for i := range files {
		f := &files[i]
		if f.size < 1 || f.size > maxBlob || f.size > left[f.kind] {
			continue
		}
		left[f.kind] -= f.size
		selected = append(selected, f)
	}
	return g.blobs(ctx, selected)
}

func (g repository) blobs(ctx context.Context, selected []*file) error {
	var batch strings.Builder
	total := 0
	for _, f := range selected {
		total += f.size
		batch.WriteString(f.id)
		batch.WriteByte('\n')
	}
	if len(selected) == 0 {
		return nil
	}
	data, err := g.read(ctx, batch.String(), total+len(selected)*128, "cat-file", "--batch")
	if err != nil {
		return err
	}
	for _, f := range selected {
		row, body, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(row) != fmt.Sprintf("%s blob %d", f.id, f.size) || len(body) <= f.size || body[f.size] != '\n' {
			return errGit
		}
		f.data = body[:f.size:f.size]
		data = body[f.size+1:]
	}
	if len(data) != 0 {
		return errGit
	}
	return nil
}
