package bench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var hunk = regexp.MustCompile(`(?m)^@@ -[0-9]+(?:,[0-9]+)? \+([0-9]+)(?:,([0-9]+))? @@`)

type checkout struct {
	dir, base, head string
}

// Synthetic histories have no remote, user gitconfig, hooks, credential helper,
// original commit author, labels, proof scripts or parent repository history.
// Fixed authorship and dates keep the git object IDs stable across variants.
func (p checkout) git(ctx context.Context, args ...string) (string, error) {
	flags := []string{
		"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false",
		"-c", "protocol.allow=never", "-c", "core.autocrlf=false",
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = p.dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + p.dir,
		"LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z",
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed", args[0])
	}
	return strings.TrimSpace(string(out)), nil
}

func (p checkout) commit(ctx context.Context, files snapshot, message string) (string, error) {
	for name, b := range files {
		dst := filepath.Join(p.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			return "", err
		}
	}
	if _, err := p.git(ctx, "add", "--force", "--all", "--", "."); err != nil {
		return "", err
	}
	if _, err := p.git(ctx, "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", message); err != nil {
		return "", err
	}
	return p.git(ctx, "rev-parse", "HEAD")
}

func prepare(ctx context.Context, parent string, c fixture) (checkout, error) {
	p := checkout{dir: filepath.Join(parent, "src")}
	if err := os.Mkdir(p.dir, 0o700); err != nil {
		return p, err
	}
	if _, err := p.git(ctx, "init", "--quiet", "--template=", "--initial-branch=main", "--object-format=sha1"); err != nil {
		return p, err
	}
	var err error
	p.base, err = p.commit(ctx, c.base, "Initial snapshot")
	if err != nil {
		return p, err
	}
	if _, err = p.git(ctx, "rm", "--quiet", "-rf", "--", "."); err != nil {
		return p, err
	}
	p.head, err = p.commit(ctx, c.head, "Update implementation")
	if err != nil {
		return p, err
	}
	for _, e := range c.Expected {
		diff, err := p.git(ctx, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=0", "-M", p.base, p.head, "--", e.Path)
		if err != nil {
			return p, err
		}
		if !overlap(diff, e.Start, e.End) {
			return p, errors.New("expected location does not intersect an added or modified line")
		}
	}
	return p, nil
}

func overlap(diff string, first, last int) bool {
	for _, m := range hunk.FindAllStringSubmatch(diff, -1) {
		start, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		count := 1
		if m[2] != "" {
			count, err = strconv.Atoi(m[2])
		}
		if err == nil && count > 0 && start <= last && start+count > first {
			return true
		}
	}
	return false
}

func validateDiffs(ctx context.Context, cases []fixture, work string) error {
	return visitCases(ctx, cases, work, nil)
}

// VisitSnapshots materializes each validated synthetic PR in its own fresh
// repository for offline diagnostics. The visitor may read the repository only
// until it returns. No case labels or proof scripts enter the checkout.
func VisitSnapshots(ctx context.Context, dir string, visit func(id, pair, checkout, base, head string) error) error {
	cases, err := loadCorpus(dir)
	if err != nil {
		return err
	}
	return visitCases(ctx, cases, "", visit)
}

func visitCases(ctx context.Context, cases []fixture, work string, visit func(id, pair, checkout, base, head string) error) error {
	for _, c := range cases {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := func() (err error) {
			tmp, err := os.MkdirTemp(work, "argus-snapshot-")
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
			p, err := prepare(ctx, tmp, c)
			if err == nil && visit != nil {
				err = visit(c.ID, c.Pair, p.dir, p.base, p.head)
			}
			return err
		}(); err != nil {
			return fmt.Errorf("case %s: %w", c.ID, err)
		}
	}
	return nil
}
