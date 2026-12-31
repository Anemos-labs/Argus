package localcheck

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/testcoverage"
)

// Scope selects the comparison. Base and Scan use committed files unless
// a local target is explicit. No comparison includes untracked files.
type Scope string

const (
	Tracked  Scope = "tracked"
	Staged   Scope = "staged"
	Unstaged Scope = "unstaged"
	Base     Scope = "base"
	FollowUp Scope = "follow_up"
	Scan     Scope = "scan"
)

type Request struct {
	Dir      string
	Scope    Scope
	Ref      string
	Head     string      // Optional full commit ID for Base or Scan. Empty selects HEAD.
	Local    LocalTarget // For Base or Scan instead of a commit. Never valid with Head.
	Plan     *review.FixPlan
	Coverage []testcoverage.Input
	// TestsOnly skips optional history and review context for checks.
	// Whole scans need the history to order test priorities.
	TestsOnly bool
}

type snapshot struct {
	source             git
	private            git
	filtered           int
	head, base, target string
	baseCommit         string
	before, after      string
	initial, index     string // local HEAD (or an empty start) and the captured index
}

func (g git) staged(ctx context.Context) ([]byte, error) {
	return g.run(ctx, nil, metaLimit, "diff", "--cached", "--raw", "--no-abbrev", "-z", "--no-renames",
		"--no-textconv", "--no-ext-diff", "--ignore-submodules=dirty", "--ita-invisible-in-index", "--")
}

func (g git) tracked(ctx context.Context) ([]byte, error) {
	return g.run(ctx, nil, metaLimit, "ls-files", "--full-name", "--stage", "-t", "-z", "--")
}

// Reconstruct the staged tree from Git's cached diff. Git omits intent-to-add
// placeholders. Removals go first to support replacing files with directories.
func (g git) stageTree(ctx context.Context, base string, raw []byte) (string, error) {
	if _, err := g.run(ctx, nil, 512, "read-tree", base); err != nil {
		return "", err
	}
	var removed, added bytes.Buffer
	for len(raw) > 0 {
		meta, tail, ok := bytes.Cut(raw, []byte{0})
		name, rest, ok2 := bytes.Cut(tail, []byte{0})
		fields := strings.Fields(string(meta))
		if !ok || !ok2 || !fs.ValidPath(string(name)) || len(fields) != 5 || !strings.HasPrefix(fields[0], ":") {
			return "", errIndex
		}
		switch fields[4] {
		case "D":
			fmt.Fprintf(&removed, "0 %s\t%s\x00", strings.Repeat("0", len(base)), name)
		case "A", "M", "T":
			if !objectID(fields[3]) || len(fields[3]) != len(base) {
				return "", errIndex
			}
			fmt.Fprintf(&added, "%s %s\t%s\x00", fields[1], fields[3], name)
		default:
			return "", errIndex
		}
		raw = rest
	}
	if _, err := g.run(ctx, append(removed.Bytes(), added.Bytes()...), 512, "update-index", "-z", "--index-info"); err != nil {
		return "", errIndex
	}
	return g.oid(ctx, "write-tree")
}

// Use an explicit index listing instead of walking the working directory.
// A tracked deletion stays a deletion even if an untracked replacement
// exists. Leave sparse entries and submodule pointers at their staged IDs.
// The temporary Git directory has no repo-defined filters or hook programs.
func (s *snapshot) workTree(ctx context.Context, src git, listing []byte) (string, error) {
	g := s.private
	var index, paths bytes.Buffer
	for len(listing) > 0 {
		entry, rest, ok := bytes.Cut(listing, []byte{0})
		metadata, name, found := bytes.Cut(entry, []byte{'\t'})
		fields := strings.Fields(string(metadata))
		if !ok || !found || len(fields) != 4 || (fields[0] != "H" && fields[0] != "S") ||
			fields[3] != "0" || !objectID(fields[2]) || !fs.ValidPath(string(name)) {
			return "", errIndex
		}
		index.Write(entry[2:])
		index.WriteByte(0)
		if fields[0] == "H" && fields[1] != "160000" {
			paths.Write(name)
			paths.WriteByte(0)
		}
		listing = rest
	}
	if _, err := g.run(ctx, nil, 512, "read-tree", "--empty"); err != nil {
		return "", err
	}
	if _, err := g.run(ctx, index.Bytes(), 512, "update-index", "-z", "--index-info"); err != nil {
		return "", errIndex
	}
	if paths.Len() > 0 {
		input, skipped, err := src.unfiltered(ctx, paths.Bytes())
		if err != nil {
			return "", err
		}
		s.filtered = skipped
		work := g
		work.tree = src.dir
		args := []string{}
		if v, _ := src.line(ctx, "config", "--local", "--bool", "--get", "core.filemode"); v == "false" {
			args = append(args, "-c", "core.filemode=false")
		}
		if v, _ := src.line(ctx, "config", "--local", "--get", "core.autocrlf"); v == "true" || v == "input" {
			args = append(args, "-c", "core.autocrlf="+v)
		}
		args = append(args, "update-index", "--remove", "-z", "--stdin")
		if _, err := work.run(ctx, input, 512, args...); err != nil {
			return "", errSnapshot
		}
	}
	return g.oid(ctx, "write-tree")
}

// A clean filter can replace a large working file with a tiny pointer.
// Leave that entry at the staged object instead of running the filter or
// silently comparing the original bytes to the pointer.
func (g git) unfiltered(ctx context.Context, paths []byte) ([]byte, int, error) {
	attrs, err := g.run(ctx, paths, metaLimit, "check-attr", "-z", "--stdin", "filter")
	if err != nil {
		return nil, 0, err
	}
	var result bytes.Buffer
	skipped := 0
	for len(paths) > 0 {
		expected, rest, ok := bytes.Cut(paths, []byte{0})
		name, tail, okName := bytes.Cut(attrs, []byte{0})
		key, tail, okKey := bytes.Cut(tail, []byte{0})
		value, more, okValue := bytes.Cut(tail, []byte{0})
		if !ok || !okName || !okKey || !okValue || !bytes.Equal(expected, name) || string(key) != "filter" {
			return nil, 0, errIndex
		}
		if string(value) == "unspecified" || string(value) == "unset" {
			result.Write(name)
			result.WriteByte(0)
		} else {
			skipped++
		}
		paths, attrs = rest, more
	}
	if len(attrs) != 0 {
		return nil, 0, errIndex
	}
	return result.Bytes(), skipped, nil
}

// A repository with a new, unborn branch has an empty baseline. Never
// mistake a repository with missing objects for an empty one.
func (g git) headCommit(ctx context.Context) (string, error) {
	head, err := g.ref(ctx, "HEAD")
	if err == nil {
		return head, nil
	}
	ref, err := g.line(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || !strings.HasPrefix(ref, "refs/heads/") {
		return "", errGit
	}
	match, err := g.run(ctx, nil, 256, "for-each-ref", "--count=1", "--format=%(objectname)", ref)
	if err != nil || len(match) != 0 {
		return "", errGit
	}
	return "", nil
}

func capture(ctx context.Context, req Request, dir string) (snapshot, error) {
	if req.Dir == "" {
		req.Dir = "."
	}
	root, err := (git{dir: req.Dir}).line(ctx, "rev-parse", "--show-toplevel")
	if err != nil || !filepath.IsAbs(root) {
		return snapshot{}, errGit
	}
	src := git{dir: root}
	dst, err := privateGit(ctx, src, dir)
	if err != nil {
		return snapshot{}, err
	}
	var head string
	if req.Head != "" {
		// A full ID must name the commit itself. Peeling a tag or resolving
		// a similarly named ref must never silently select another object.
		head, err = src.ref(ctx, req.Head)
		if err != nil || !strings.EqualFold(head, req.Head) {
			return snapshot{}, errHead
		}
	} else {
		head, err = src.headCommit(ctx)
		if err != nil {
			return snapshot{}, err
		}
	}
	s := snapshot{source: src, private: dst, head: head, base: head, target: head}
	if req.Scope == FollowUp {
		// Work from the reviewed commit itself. A fork point after a
		// rebase may contain different lines under the same path.
		if head == "" || len(req.Plan.Head) != len(head) {
			return snapshot{}, errPlanBase
		}
		if _, err := src.run(ctx, nil, 128, "merge-base", "--is-ancestor", req.Plan.Head, head); err != nil {
			return snapshot{}, errPlanBase
		}
		s.base = req.Plan.Head
	}
	if (req.Scope == Scan || req.Scope == Base) && (req.Ref != "" || req.Local == "") {
		if head == "" {
			return snapshot{}, errRef
		}
		if req.Ref != "" {
			ref, e := src.ref(ctx, req.Ref)
			if e != nil || req.Head != "" && objectID(req.Ref) && !strings.EqualFold(ref, req.Ref) {
				return snapshot{}, errRef
			}
			s.baseCommit = ref
			s.base, err = src.oid(ctx, "merge-base", "--all", ref, head)
			if err != nil {
				if shallow, _ := src.line(ctx, "rev-parse", "--is-shallow-repository"); shallow == "true" {
					return snapshot{}, errShallow
				}
				return snapshot{}, errHistory
			}
		}
		if req.Local == "" {
			s.before, err = dst.oid(ctx, "rev-parse", "--verify", s.base+"^{tree}")
			if err != nil {
				return snapshot{}, err
			}
			s.after, err = dst.oid(ctx, "rev-parse", "--verify", s.target+"^{tree}")
			return s, err
		}
	}
	s.initial = head
	if head == "" {
		tree, e := dst.oid(ctx, "write-tree")
		if e != nil {
			return snapshot{}, e
		}
		s.base, err = dst.commit(ctx, tree)
		if err != nil {
			return snapshot{}, err
		}
		s.initial = s.base
	}
	return s.captureLocal(ctx, req)
}

func (s snapshot) captureLocal(ctx context.Context, req Request) (snapshot, error) {
	src, dst := s.source, s.private
	stagedOnly := req.Scope == Staged || req.Local == Index
	var err error
	var staged, tracked []byte
	if req.Scope != FollowUp {
		staged, err = src.staged(ctx)
		if err != nil {
			return snapshot{}, err
		}
		// The cached diff is relative to HEAD. Applying it at the fork
		// would silently drop files already committed on this branch.
		s.index = s.initial
		if len(staged) > 0 {
			tree, e := dst.stageTree(ctx, s.initial, staged)
			if e != nil {
				return snapshot{}, e
			}
			s.index, err = dst.commit(ctx, tree)
			if err != nil {
				return snapshot{}, err
			}
		}
		if stagedOnly {
			s.target = s.index
			s.after, err = dst.oid(ctx, "rev-parse", "--verify", s.index+"^{tree}")
			if err != nil {
				return snapshot{}, err
			}
		} else if req.Scope == Unstaged {
			s.base = s.index
		}
	}
	if !stagedOnly {
		tracked, err = src.tracked(ctx)
		if err != nil {
			return snapshot{}, err
		}
		s.after, err = s.workTree(ctx, src, tracked)
		if err != nil {
			return snapshot{}, err
		}
		s.target, err = dst.commit(ctx, s.after)
		if err != nil {
			return snapshot{}, err
		}
	}
	if now, e := src.headCommit(ctx); e != nil || now != s.head {
		return snapshot{}, errMoved
	}
	if req.Ref != "" {
		if now, e := src.ref(ctx, req.Ref); e != nil || now != s.baseCommit {
			return snapshot{}, errMoved
		}
	}
	if req.Scope != FollowUp {
		if now, e := src.staged(ctx); e != nil || !bytes.Equal(now, staged) {
			return snapshot{}, errMoved
		}
	}
	if !stagedOnly {
		if now, e := src.tracked(ctx); e != nil || !bytes.Equal(now, tracked) {
			return snapshot{}, errMoved
		}
	}
	if req.Scope == Scan && req.Ref == "" {
		// A standalone scan indexes just the selected tree.
		s.base, s.before = s.target, s.after
	} else {
		s.before, err = dst.oid(ctx, "rev-parse", "--verify", s.base+"^{tree}")
	}
	return s, err
}
