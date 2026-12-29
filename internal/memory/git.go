package memory

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const gitBatch = 96

func (file Evidence) valid(hashLength int) bool {
	return (file.Mode == "100644" || file.Mode == "100755") &&
		len(file.Blob) == hashLength && shaPattern.MatchString(file.Blob)
}

// inspectTree resolves literal path names against a commit's tree. It does not
// follow symlinks, enter submodules or depend on checked-out working files.
func inspectTree(ctx context.Context, checkout, sha string, paths []string, checked map[string]Evidence) error {
	if checkout == "" || !shaPattern.MatchString(sha) {
		return ErrEvidence
	}
	dir, err := filepath.Abs(checkout)
	if err != nil {
		return ErrEvidence
	}
	gitDir := filepath.Join(dir, ".git")
	info, err := os.Lstat(gitDir)
	if err != nil || !info.IsDir() {
		return ErrEvidence
	}
	// Bound command-line and subprocess output sizes even if every note
	// specifies MaxPaths distinct, very long paths.
	for _, group := range independentPaths(paths) {
		for names := range slices.Chunk(group, gitBatch) {
			args := []string{
				"--git-dir=" + gitDir, "--literal-pathspecs", "--no-replace-objects",
				"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
				"-c", "protocol.allow=never",
				"ls-tree", "--full-tree", "-z", sha + "^{commit}", "--",
			}
			cmd := exec.CommandContext(ctx, "git", append(args, names...)...)
			cmd.Dir = dir
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"), "LC_ALL=C",
				"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1",
				"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1",
				"GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_ALLOW_PROTOCOL=",
			}
			cmd.WaitDelay = time.Second
			var out gitOutput
			cmd.Stdout = &out
			if err := cmd.Run(); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return ErrEvidence
			}
			if err := parseTree(out.buf.String(), names, len(sha), checked); err != nil {
				return err
			}
		}
	}
	return nil
}

// Asking ls-tree about both "dir" and "dir/file" at once can expand every
// sibling of "file". Split sorted names so checking a directory as evidence
// cannot interfere with legitimate notes under it.
func independentPaths(paths []string) [][]string {
	group := make(map[string]int, len(paths))
	var batches [][]string
	for _, p := range paths {
		n := 0
		for i := strings.LastIndexByte(p, '/'); i >= 0; i = strings.LastIndexByte(p[:i], '/') {
			if parent, ok := group[p[:i]]; ok {
				n = parent + 1
				break
			}
		}
		if n == len(batches) {
			batches = append(batches, nil)
		}
		group[p] = n
		batches[n] = append(batches[n], p)
	}
	return batches
}

// parseTree expects Git's NUL-terminated default ls-tree record format.
// The empty Evidence value marks a missing or unsuitable file.
func parseTree(out string, paths []string, hashLength int, checked map[string]Evidence) error {
	requested := make(map[string]bool, len(paths))
	for _, p := range paths {
		requested[p] = true
		checked[p] = Evidence{}
	}
	for out != "" {
		record, tail, ok := strings.Cut(out, "\x00")
		if !ok {
			return ErrEvidence
		}
		out = tail
		meta, path, ok := strings.Cut(record, "\t")
		if !ok || !requested[path] {
			return ErrEvidence
		}
		delete(requested, path)
		fields := strings.Fields(meta)
		if len(fields) != 3 || len(fields[2]) != hashLength || !shaPattern.MatchString(fields[2]) {
			return ErrEvidence
		}
		file := Evidence{Path: path, Mode: fields[0], Blob: fields[2]}
		switch {
		case fields[1] == "blob" && file.valid(hashLength):
			checked[path] = file
		case fields[1] == "tree" && file.Mode == "040000",
			fields[1] == "commit" && file.Mode == "160000",
			fields[1] == "blob" && file.Mode == "120000":
			// These are real Git entries, but cannot establish file evidence.
		default:
			return ErrEvidence
		}
	}
	return nil
}

type gitOutput struct{ buf bytes.Buffer }

func (o *gitOutput) Write(p []byte) (int, error) {
	if o.buf.Len()+len(p) > 64<<10 {
		return 0, ErrEvidence
	}
	return o.buf.Write(p)
}
