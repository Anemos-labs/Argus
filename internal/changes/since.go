package changes

import (
	"context"
	"errors"
)

// Revision names the two commits GitHub associated with a PR review.
type Revision struct{ Base, Head string }

// PathsSince returns the net path changes between two reviewed commits,
// including files that no longer differ from the common fork. Only Git
// metadata is read. Never fetch a missing commit or open historical blobs.
func PathsSince(ctx context.Context, dir string, previous, current Revision, fork string) ([]string, error) {
	for _, id := range []string{previous.Base, current.Base, fork} {
		if !validID(id) || len(id) != len(current.Head) {
			return nil, errors.New("changes: invalid review comparison")
		}
	}
	g, err := openGit(ctx, dir, previous.Head, current.Head)
	if err != nil {
		return nil, err
	}
	// A rebase can make an unrelated change look like a fix. Require
	// forward history and the same unique fork, even if the target moved.
	if _, err = g.read("", 256, "merge-base", "--is-ancestor", previous.Head, current.Head); err != nil {
		return nil, err
	}
	for _, revision := range []Revision{previous, current} {
		got, err := g.read("", 256, "merge-base", "--all", revision.Base, revision.Head)
		if err != nil {
			return nil, err
		}
		if string(got) != fork+"\n" {
			return nil, errors.New("changes: review base changed")
		}
	}
	return g.pathNames(previous.Head, current.Head)
}

// LocalPaths compares two pinned snapshots in a disposable local repository.
// A staged snapshot can have no parents. Published PRs use PathsSince, which
// additionally checks the lineage of the two reviewed commits.
func LocalPaths(ctx context.Context, dir, before, after string) ([]string, error) {
	g, err := openGit(ctx, dir, before, after)
	if err != nil {
		return nil, err
	}
	return g.pathNames(before, after)
}

func (g git) pathNames(before, after string) ([]string, error) {
	paths, skipped, err := g.list(before, after)
	if err != nil {
		return nil, err
	}
	if skipped.partial {
		return nil, errors.New("changes: incomplete review comparison")
	}
	names := make([]string, len(paths))
	for i, file := range paths {
		names[i] = file.path
	}
	return names, nil
}
