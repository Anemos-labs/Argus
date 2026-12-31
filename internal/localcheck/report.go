package localcheck

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/testcoverage"
)

// Report is a stable, source-free local result. Head, BaseCommit and MergeBase identify
// real commits. BeforeTree and AfterTree can be ephemeral Git tree IDs.
type Report struct {
	Version        int                     `json:"version"`
	Scope          Scope                   `json:"scope"`
	Head           string                  `json:"head,omitempty"`
	CanCheckParent bool                    `json:"-"` // Hint for an empty local comparison.
	BaseCommit     string                  `json:"baseCommit,omitempty"`
	MergeBase      string                  `json:"mergeBase,omitempty"`
	BeforeTree     string                  `json:"beforeTree"`
	AfterTree      string                  `json:"afterTree"`
	Workspace      *Workspace              `json:"workspace,omitempty"`
	Review         *review.ChangePreview   `json:"review,omitempty"`
	FollowUp       *FollowUpReport         `json:"followUp,omitempty"`
	Coverage       *testcoverage.Report    `json:"coverage,omitempty"`
	Gaps           bool                    `json:"gaps"`
	Filtered       int                     `json:"filtered,omitempty"`
	Changes        []Change                `json:"changes"`
	Map            *MapStats               `json:"map,omitempty"`
	Files          []codemap.ScanFile      `json:"files,omitempty"`
	TestPriorities []int                   `json:"testPriorities,omitempty"`
	Patterns       *codemap.ChangePatterns `json:"patterns,omitempty"`
	Depth          int                     `json:"depth,omitempty"`
	Tests          []Impact                `json:"tests"`
	TestPlan       *TestPlan               `json:"testPlan,omitempty"`
	Callers        []Impact                `json:"callers"`
	Checks         []Check                 `json:"checks"`
	Comparison     *Comparison             `json:"comparison,omitempty"`
}

type MapStats struct {
	Files           int  `json:"files"`
	Tests           int  `json:"tests"`
	Links           int  `json:"links"`
	Skipped         int  `json:"skipped"`
	Excluded        int  `json:"excluded"`
	Unresolved      int  `json:"unresolved"`
	Tentative       int  `json:"tentative,omitempty"`
	Partial         bool `json:"partial"`
	PreviousPartial bool `json:"previousPartial,omitempty"`
	ImportLimit     bool `json:"importLimit,omitempty"`
}

type Change struct {
	Path    string `json:"path"`
	Deleted bool   `json:"deleted,omitempty"`
	Test    bool   `json:"test,omitempty"`
	Mapped  bool   `json:"mapped,omitempty"`
	// A short list of starting points, including surviving anchors for
	// deletions. Only the Git comparison identifies the full change.
	AfterLines []int `json:"afterLines,omitempty"`
	// As in ScanFile, zero means no known route or a test itself. For a
	// deletion these counts describe the file before the change.
	TestDistance int  `json:"testDistance,omitempty"`
	TestViaEmbed bool `json:"testViaEmbed,omitempty"`
	Consumers    int  `json:"consumers,omitempty"`
	// One current route per eligible edit. A single test can exercise
	// several edits even though Report.Tests lists each test just once.
	TestRoute []string `json:"testRoute,omitempty"`
}

type Impact struct {
	Path string `json:"path"`
	// Route starts at the caller or test and ends at an edited file.
	// It is evidence from one revision, never a mix of old and new edges.
	Route    []string `json:"route"`
	Previous bool     `json:"previous,omitempty"`
}

type Check struct {
	Kind    string   `json:"kind"`
	Path    string   `json:"path"`
	Related []string `json:"related,omitempty"`
	Message string   `json:"message"`
	// A scan's example loop can omit members of the same component.
	// Members holds the complete component as indices into Report.Files.
	Members []int  `json:"members,omitempty"`
	Status  string `json:"status,omitempty"`
}

var safeRef = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./~^-]{0,254}$`)

func (req Request) validate() error {
	if req.Local != "" && (req.Local != Index && req.Local != Worktree || req.Scope != Base && req.Scope != Scan || req.Head != "") {
		return errors.New("choose a staged or working tree only for a branch comparison or scan without --head")
	}
	if req.Head != "" && (!objectID(req.Head) || req.Scope != Base && req.Scope != Scan) {
		return errHead
	}
	if req.Scope == FollowUp || req.Plan != nil {
		if req.Scope != FollowUp || req.Ref != "" || !req.Plan.Valid() {
			return errPlan
		}
		return nil
	}
	switch req.Scope {
	case Tracked, Staged, Unstaged:
		if req.Ref == "" {
			return nil
		}
	case Base, Scan:
		if req.Scope == Scan && req.Ref == "" || safeRef.MatchString(req.Ref) {
			return nil
		}
	}
	return errRef
}

// Run always cleans up on normal completion, error and cancellation. No
// working path, credential, command output or source goes into an error.
func Run(ctx context.Context, req Request) (Report, error) {
	if req.Scope == "" {
		req.Scope = Tracked
	}
	if err := req.validate(); err != nil {
		return Report{}, err
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	dir, err := os.MkdirTemp("", "argus-check-")
	if err != nil {
		return Report{}, errWorkspace
	}
	result, err := analyze(ctx, req, dir)
	if os.RemoveAll(dir) != nil {
		return Report{}, errors.New("could not remove the private argus-check directory in the temporary folder")
	}
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}
	return result, err
}

func analyze(ctx context.Context, req Request, dir string) (Report, error) {
	s, err := capture(ctx, req, dir)
	if err != nil {
		return Report{}, err
	}
	r := Report{Version: 1, Scope: req.Scope, Head: s.head, BeforeTree: s.before, AfterTree: s.after,
		Workspace: s.workspace(ctx, req), Filtered: s.filtered, Gaps: s.filtered > 0,
		Changes: []Change{}, Tests: []Impact{}, Callers: []Impact{}, Checks: []Check{}}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if req.Ref != "" {
		r.BaseCommit = s.baseCommit
		r.MergeBase = s.base
	}
	empty := req.Scope != Scan && req.Scope != FollowUp && s.before == s.after
	// Offer the previous commit only when Git can resolve it locally.
	// The first commit and a shallow checkout can both lack a parent.
	if w := r.Workspace; empty && req.Scope == Tracked && s.head != "" && !r.Gaps && w != nil && !w.Unavailable && w.Restored == 0 {
		_, err := s.source.ref(ctx, s.head+"~1")
		r.CanCheckParent = err == nil
	}
	if empty && len(req.Coverage) == 0 {
		return r, nil
	}
	var inputs review.PreviewEdits
	var diff changes.Diff
	if req.Scope == FollowUp {
		var states []changes.LineState
		diff, states, err = changes.ReadReviewAt(ctx, s.private.dir, s.base, s.target, req.Plan.Positions())
		if err != nil {
			return Report{}, errGit
		}
		inputs.Diff = diff
		r.recordProgress(req.Plan, states)
	} else if req.Scope != Scan {
		inputs, err = review.ReadPreviewEdits(ctx, s.private.dir, s.base, s.target)
		diff = inputs.Diff
		if err != nil {
			return Report{}, errGit
		}
	}
	maps, err := codemap.ScanRevisions(ctx, s.private.dir, s.base, s.target)
	if err != nil {
		return Report{}, errors.New("could not build a local source map from the selected Git objects")
	}
	// Never compare against the temporary commits for the index or
	// working files. In branch mode, don't let the PR suggest itself.
	anchor := s.head
	if req.Scope == Base || req.Scope == FollowUp {
		anchor = s.base
	}
	edited, targets := r.targetPaths(diff)
	if req.Scope == Scan {
		targets = nil
	}
	if len(req.Coverage) != 0 {
		r.Coverage, err = coverageReport(ctx, s.source.dir, req, maps.After.Files, diff, targets)
		if err != nil {
			return Report{}, err
		}
		if empty {
			return r, nil
		}
	}
	if (!req.TestsOnly || req.Scope == Scan) && anchor != "" && (targets == nil || len(targets) > 0 && diff.InventoryComplete) {
		// Only the original checkout knows the shallow boundary. Even
		// shared object stores can hold commits hidden from this branch.
		history, cancel := context.WithTimeout(ctx, 3*time.Second)
		list, e := s.source.run(history, nil, 8192, "rev-list", "--first-parent", "--max-count="+strconv.Itoa(codemap.HistoryLimit+1), anchor, "--")
		if e == nil {
			historyMaps := maps
			if req.Scope == Scan {
				// Use files from the selected snapshot, including local
				// additions. History still ends at a real commit.
				historyMaps.Before = maps.After
			}
			r.Patterns = codemap.LocalPatterns(history, s.private.dir, anchor, list, historyMaps, targets, edited)
		}
		cancel()
		maps.After.Patterns = r.Patterns
	}
	if req.Scope != Scan {
		preview := review.PreviewChange(ctx, s.private.dir, s.base, s.target, inputs, maps, !req.TestsOnly)
		r.Review = &preview
		r.Gaps = r.Gaps || !preview.InventoryComplete || preview.Binary != 0 || preview.Excluded != 0 || preview.Paths == 0 && s.before != s.after
	}
	r.populate(maps, diff, edited, targets)
	return r, ctx.Err()
}
