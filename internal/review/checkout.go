package review

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/github"
)

var objectID = regexp.MustCompile("^[0-9a-f]{40}$")

// Restrict the checkout to actual commits fetched from GitHub for this job.
// No user config, credential helper, hook, submodule or filter runs here.
// A repository can supply arbitrary stderr. Never put it in a log or PR.
func git(ctx context.Context, dir, token string, args ...string) (string, error) {
	options := []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "core.symlinks=false",
		"-c", "protocol.allow=never",
		"-c", "protocol.https.allow=always",
		"-c", "http.followRedirects=false",
		"-c", "fetch.fsckObjects=true",
		"-c", "gc.auto=0",
		// No one reuses this job's local ref updates. Logging them can
		// block on hostname lookup twice to build a committer identity
		// (fetch and HEAD). The commit graph is unaffected.
		"-c", "core.logAllRefUpdates=false",
	}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_REPLACE_OBJECTS=1", "GIT_ATTR_NOSYSTEM=1"}
	if token != "" {
		auth := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+auth)
		if proxy := os.Getenv("HTTPS_PROXY"); proxy != "" {
			cmd.Env = append(cmd.Env, "HTTPS_PROXY="+proxy)
		}
	}
	var out strings.Builder
	cmd.Stdout = &limited{w: &out, n: 512}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s failed: %w", args[0], err)
	}
	return strings.TrimSpace(out.String()), nil
}

type checkoutRevision struct {
	mergeBase string
	target    string // The fetched target tip, which can differ from the PR's base field.
}

var errTargetMismatch = errors.New("the reported base matches neither the target tip nor its unique merge base")

// checkout fetches the default branch for validating memory and the PR's base
// and head, which need not be on that branch. Do not persist authentication or
// even a remote URL in the repository. The scan uses Git's PR merge base.
func checkout(ctx context.Context, token, repo, defaultBranch, trusted, dir string, pr *github.PullRequest) (*checkoutRevision, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if token == "" || !github.ValidRepo(repo) || !objectID.MatchString(trusted) {
		return nil, errors.New("invalid repository revision")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	if _, err := git(ctx, dir, "", "init", "--template=", "-q"); err != nil {
		return nil, err
	}
	refs := []string{"+refs/heads/" + defaultBranch + ":refs/remotes/argus/trusted"}
	expected := map[string]string{"trusted": trusted}
	head := trusted
	if pr != nil {
		if pr.Number <= 0 || !strings.EqualFold(repo, pr.Base.Repo.FullName) || !objectID.MatchString(pr.Head.SHA) || !objectID.MatchString(pr.Base.SHA) {
			return nil, errors.New("invalid review revision")
		}
		if _, err := git(ctx, dir, "", "check-ref-format", "refs/heads/"+pr.Base.Ref); err != nil {
			return nil, err
		}
		refs = append(refs, fmt.Sprintf("+refs/pull/%d/head:refs/remotes/argus/pr", pr.Number), "+refs/heads/"+pr.Base.Ref+":refs/remotes/argus/base")
		head = pr.Head.SHA
		expected["pr"] = pr.Head.SHA
	}
	if _, err := git(ctx, dir, "", "check-ref-format", "refs/heads/"+defaultBranch); err != nil {
		return nil, err
	}
	args := []string{"fetch", "-q", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head"}
	if pr == nil {
		args = append(args, "--depth=1")
	}
	args = append(args, "https://github.com/"+repo+".git")
	if _, err := git(ctx, dir, token, append(args, refs...)...); err != nil {
		return nil, err
	}
	for ref, sha := range expected {
		got, err := git(ctx, dir, "", "rev-parse", "--verify", "refs/remotes/argus/"+ref+"^{commit}")
		if err != nil || got != sha {
			return nil, errors.New("repository moved during fetch")
		}
	}
	if pr == nil {
		// An index refresh only needs immutable objects, no working tree.
		return &checkoutRevision{mergeBase: trusted, target: trusted}, nil
	}
	target, err := git(ctx, dir, "", "rev-parse", "--verify", "refs/remotes/argus/base^{commit}")
	if err != nil || !objectID.MatchString(target) || (pr.Base.Ref == defaultBranch && target != trusted) {
		return nil, errTargetMismatch
	}
	// GitHub can report the common ancestor while the target has advanced.
	// Prove the comparison against the fetched refs. An arbitrary ancestor or
	// one choice among multiple merge bases is not enough to explain a mismatch.
	args = []string{"merge-base"}
	if target != pr.Base.SHA {
		args = append(args, "--all")
	}
	base, err := git(ctx, dir, "", append(args, target, head)...)
	if err != nil || !objectID.MatchString(base) || (target != pr.Base.SHA && base != pr.Base.SHA) {
		return nil, errTargetMismatch
	}
	// All PRs use immutable objects. Never materialize repository files,
	// even in this short-lived control-plane directory.
	if _, err := git(ctx, dir, "", "update-ref", "--no-deref", "HEAD", head); err != nil {
		return nil, err
	}
	return &checkoutRevision{mergeBase: base, target: target}, nil
}
