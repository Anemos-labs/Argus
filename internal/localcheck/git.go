// Package localcheck builds a read-only developer report. All writes go to
// a disposable repository. Model, service and GitHub credentials are unused.
package localcheck

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var (
	errGit       = errors.New("Git could not read the local repository. Check that the requested objects are available locally")
	errIndex     = errors.New("cannot read the index. Resolve any merge conflicts or use --base to inspect committed changes")
	errSize      = errors.New("Git metadata exceeds the 32 MiB local check limit")
	errWorkspace = errors.New("could not create the temporary review workspace")
	errSnapshot  = errors.New("could not snapshot tracked edits. Check local file permissions and available disk space, or use --staged")
	errMoved     = errors.New("the selected revision or index changed during capture. Run the check again")
	errRef       = errors.New("--base needs a valid branch or commit available in this checkout")
	errHistory   = errors.New("Git could not identify a single branch point. Check that both commits share history")
	errShallow   = errors.New("both commits are present, but Git could not find a single branch point in this shallow clone. Fetch more history for both branches or use a full clone")
	errHead      = errors.New("--head needs a full commit ID available in this checkout")
)

const metaLimit = 32 << 20

type git struct {
	dir string
	// Set only on the private repository while collecting tracked edits.
	tree string
}

func (g git) run(ctx context.Context, input []byte, limit int, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := []string{"--no-pager", "--no-replace-objects", "--no-optional-locks", "--literal-pathspecs",
		"-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.attributesFile=" + os.DevNull, "-c", "core.excludesFile=" + os.DevNull,
		"-c", "submodule.recurse=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}
	if g.tree != "" {
		opts = append(opts, "--git-dir="+filepath.Join(g.dir, ".git"), "--work-tree="+g.tree)
	}
	cmd := exec.CommandContext(ctx, "git", append(opts, args...)...)
	cmd.Dir = g.dir
	if g.tree != "" {
		cmd.Dir = g.tree
	}
	// Never inherit a credential helper, external diff driver, redirected
	// object store, hooks or a caller's index writes. Commit metadata in
	// this workspace is synthetic and stable across repeated invocations.
	cmd.Env = []string{
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "LC_ALL=C",
		"GIT_AUTHOR_NAME=Argus", "GIT_COMMITTER_NAME=Argus",
		"GIT_AUTHOR_EMAIL=local@example.invalid", "GIT_COMMITTER_EMAIL=local@example.invalid",
		"GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z",
	}
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, errGit
	}
	out, readErr := io.ReadAll(io.LimitReader(pipe, int64(limit)+1))
	if readErr != nil || len(out) > limit {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(out) > limit {
		return nil, errSize
	}
	if readErr != nil || waitErr != nil {
		return nil, errGit
	}
	return out, nil
}

func (g git) line(ctx context.Context, args ...string) (string, error) {
	out, err := g.run(ctx, nil, 8192, args...)
	if err != nil {
		return "", err
	}
	s := strings.TrimSuffix(string(out), "\n")
	if s == "" || strings.ContainsAny(s, "\r\n\x00") {
		return "", errGit
	}
	return s, nil
}

func objectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.Trim(s, "0") != ""
}

func (g git) oid(ctx context.Context, args ...string) (string, error) {
	id, err := g.line(ctx, args...)
	if err != nil {
		return "", err
	}
	if !objectID(id) {
		return "", errGit
	}
	return id, nil
}

func (g git) ref(ctx context.Context, ref string) (string, error) {
	return g.oid(ctx, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
}

// Borrow immutable objects by absolute path. This works with both linked
// worktrees and standalone clones. The temporary repo has no remotes.
func privateGit(ctx context.Context, src git, dir string) (git, error) {
	objects, err := src.line(ctx, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil || !filepath.IsAbs(objects) {
		return git{}, errGit
	}
	format, err := src.line(ctx, "rev-parse", "--show-object-format")
	if err != nil || format != "sha1" && format != "sha256" {
		return git{}, errGit
	}
	dst := git{dir: filepath.Join(dir, "repo")}
	if os.Mkdir(dst.dir, 0700) != nil {
		return git{}, errWorkspace
	}
	if _, err := dst.run(ctx, nil, 512, "init", "--quiet", "--template=", "--object-format="+format); err != nil {
		return git{}, err
	}
	info := filepath.Join(dst.dir, ".git", "objects", "info")
	if os.MkdirAll(info, 0700) != nil || os.WriteFile(filepath.Join(info, "alternates"), []byte(objects+"\n"), 0600) != nil {
		return git{}, errWorkspace
	}
	return dst, nil
}

func (g git) commit(ctx context.Context, tree string) (string, error) {
	return g.oid(ctx, "commit-tree", tree, "-m", "Temporary local check")
}
