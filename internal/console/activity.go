package console

import (
	"context"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

// runView is the wire-only overlay for the authenticated state endpoint.
// Neither the catalog nor final review accounting contains these estimates.
type runView struct {
	*Run
	Live            *liveActivity     `json:"live,omitempty"`
	CheckComparison map[string]string `json:"checkComparison,omitempty"`
	EarlierFindings []earlierFindings `json:"earlierFindings,omitempty"`
}

type liveActivity struct {
	Stage        string            `json:"stage"`
	StageTimes   []stageTime       `json:"stageTimes,omitempty"`
	Since        time.Time         `json:"since"`
	LastEvent    time.Time         `json:"lastEvent,omitzero"`
	Events       int               `json:"events"`
	Responses    int               `json:"responses"`
	InputTokens  int               `json:"inputTokens"`
	OutputTokens int               `json:"outputTokens"`
	Groups       []liveGroup       `json:"groups"`
	Deadline     time.Time         `json:"deadline"`
	ReuseGraph   bool              `json:"reuseGraph,omitempty"`
	Graph        *codemap.Activity `json:"graph,omitempty"`
	Targets      []string          `json:"targets,omitempty"`
}

type liveGroup struct {
	Label         string                  `json:"label"`
	Expected      int                     `json:"expected"`
	Started       int                     `json:"started"`
	Retrying      int                     `json:"retrying,omitempty"`
	Active        int                     `json:"active"`
	Workers       int                     `json:"workers"`
	Responses     int                     `json:"responses"`
	Events        int                     `json:"events"`
	LastEvent     time.Time               `json:"lastEvent,omitzero"`
	Done          bool                    `json:"done"`
	Agents        []harness.AgentActivity `json:"agents,omitempty"`
	input, output int
}

// Service.mu protects membership only. Worker callbacks never take it.
// A state request can copy the small live view while holding Service.mu.
type runActivity struct {
	mu       sync.Mutex
	team     int
	parallel bool
	view     liveActivity
}

func newRunActivity(ctx context.Context, cfg review.Config, pr bool, start time.Time) *runActivity {
	// History retains the original project limit. Display only the
	// effective live roster for this dispatch.
	roster := cfg.PRWorkerLimit()
	deadline := start.Add(cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d.UTC()
	}
	groups := []liveGroup{}
	parallel := cfg.FileOnly && len(cfg.Models) > 0 && !cfg.Panel
	switch {
	case !pr:
		// Index-only jobs never start model sessions.
	case cfg.Panel:
		for i := range roster {
			groups = append(groups, liveGroup{Label: fmt.Sprintf("Reviewer %d", i+1), Expected: 1})
		}
		// The coordinator is an additional process, not a reviewer vote.
		groups = append(groups, liveGroup{Label: "Coordinator"})
	case len(cfg.Models) > 0:
		for i, model := range cfg.Models {
			expected := 0
			if !parallel {
				expected = harness.GroupSize(roster, len(cfg.Models), i)
			}
			groups = append(groups, liveGroup{Label: model, Expected: expected})
		}
	default:
		groups = append(groups, liveGroup{Label: "Astra 6.3", Expected: roster})
	}
	return &runActivity{team: roster, parallel: parallel, view: liveActivity{
		Stage: "access", Since: start, Deadline: deadline, Groups: groups,
		StageTimes: []stageTime{{Stage: "access", Visits: 1}},
	}}
}

func (a *runActivity) stage(stage string) {
	if !knownStage(stage) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &a.view
	if stage == "search" || stage == "review" || stage == "synthesis" {
		// Successive passes may both be named review. Each creates new
		// processes with fresh cumulative counters at the same group indexes.
		for i, g := range v.Groups {
			expected := g.Expected
			if v.Stage == "synthesis" {
				expected = harness.GroupSize(a.team, len(v.Groups), i)
			}
			// Parallel assignments are reported by the dispatcher. The
			// project's concurrency ceiling cannot predict their count.
			if a.parallel || stage == "synthesis" {
				expected = 0
			}
			v.Groups[i] = liveGroup{Label: g.Label, Expected: expected}
		}
		v.LastEvent = time.Time{}
		if stage == "review" || stage == "search" {
			v.Targets = nil
		}
	} else if stage == v.Stage {
		return
	}
	v.changeStage(stage, time.Now().UTC())
}

func (a *runActivity) observe(event harness.Activity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &a.view
	if v.Stage != "search" && v.Stage != "review" && v.Stage != "synthesis" || event.Group < 0 || event.Group >= len(v.Groups) {
		return
	}
	g := &v.Groups[event.Group]
	if g.Done || event.Events <= g.Events || event.Responses < g.Responses || event.Workers < g.Workers ||
		event.InputTokens < 0 || event.OutputTokens < 0 {
		return
	}
	// A terminal snapshot can correct provisional token counts. Replace,
	// never add, the previous sample for this process.
	g.Events, g.Responses, g.Workers, g.Done = event.Events, event.Responses, event.Workers, event.Done
	g.Started, g.Active, g.Retrying = event.Started, event.Active, event.Retrying
	if event.Expected > 0 {
		g.Expected = event.Expected
	}
	g.input, g.output = event.InputTokens, event.OutputTokens
	g.Agents = slices.Clone(event.Agents)
	v.LastEvent = time.Now().UTC()
	g.LastEvent = v.LastEvent
}

func (a *runActivity) graph(progress codemap.Activity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.view.Stage == "map" {
		// The mapper publishes immutable snapshots. Replace the pointer
		// instead of modifying a graph already being encoded by the API.
		a.view.Graph = &progress
	}
}

func (a *runActivity) targets(paths []string) {
	// Accept only the bounded, repository-relative names from the pass.
	const limit = 40
	targets := make([]string, 0, min(len(paths), limit))
	for _, p := range paths {
		if len(p) <= 512 && p != "." && fs.ValidPath(p) && !strings.ContainsAny(p, "\\:") && strings.IndexFunc(p, unicode.IsControl) < 0 {
			targets = append(targets, p)
			if len(targets) == limit {
				break
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.view.Stage == "review" {
		a.view.Targets = targets
	}
}

func (a *runActivity) snapshot() *liveActivity {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.view
	v.StageTimes = slices.Clone(v.StageTimes)
	v.Groups = slices.Clone(v.Groups)
	v.Targets = slices.Clone(v.Targets)
	// Each process can independently reach the reporting ceiling.
	add := func(sum, n int) int { return min(sum, math.MaxInt-n) + n }
	for i, g := range v.Groups {
		v.Groups[i].Agents = slices.Clone(g.Agents)
		v.Events = add(v.Events, g.Events)
		v.Responses = add(v.Responses, g.Responses)
		v.InputTokens = add(v.InputTokens, g.input)
		v.OutputTokens = add(v.OutputTokens, g.output)
	}
	return &v
}

// Both state endpoints hold Service.mu here. An operator can cancel a run
// before its worker exits, so membership alone is not proof of activity.
func (s *Service) liveForRun(r *Run) *liveActivity {
	if r.FinishedAt == nil && r.StartedAt != nil && r.Status == "running" {
		if a := s.activity[r.ID]; a != nil {
			return a.snapshot()
		}
	}
	return nil
}

// runViews uses the cloned run records so the caller can safely redact
// private comparison metadata before encoding the full dashboard.
func (s *Service) runViews(runs []Run) []runView {
	views := make([]runView, len(runs))
	for i := range runs {
		views[i] = runView{Run: &runs[i], Live: s.liveForRun(&runs[i])}
	}
	return views
}
