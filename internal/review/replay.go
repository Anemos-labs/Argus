// Replay a pinned public change without a GitHub client or project state.
package review

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

// ReplayOptions deliberately has no free-form prompts, expected findings,
// GitHub settings, project notes, or paths to scorer output.
type ReplayOptions struct {
	Dir, Base, Head string
	Context, Depth  string
	Team            int
	Models          []string
	Timeout         time.Duration
	Budget          float64
	Live, Claims    bool
}

// ReplayResult keeps failures and partial reviews visible to the scorer.
// Only an explicit local export includes issue descriptions and anchors.
type ReplayResult struct {
	Base            string          `json:"base"`
	Head            string          `json:"head"`
	Context         string          `json:"context"`
	Depth           string          `json:"depth"`
	Team            int             `json:"team"`
	Models          []string        `json:"models,omitempty"`
	Status          string          `json:"status"`
	StoppedAt       string          `json:"stoppedAt,omitempty"`
	Explanation     string          `json:"explanation,omitempty"`
	Coverage        *ReviewCoverage `json:"coverage,omitempty"`
	Sources         *ReviewSources  `json:"sources,omitempty"`
	DurationMS      int64           `json:"durationMs"`
	Workers         int             `json:"workers"`
	Turns           int             `json:"providerTurns"`
	Cutoffs         int             `json:"cutoffs"`
	InputTokens     int             `json:"inputTokens"`
	OutputTokens    int             `json:"outputTokens"`
	ReasoningTokens int             `json:"reasoningTokens"`
	CostUSD         float64         `json:"costUsd"`
	Proposals       int             `json:"proposals"`
	Confirmed       int             `json:"confirmed"`
	Unconfirmed     int             `json:"unconfirmed"`
	Withheld        int             `json:"withheld"`
	Claims          []ReplayClaim   `json:"claims,omitempty"`
}

type ReplayClaim struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Severity  string `json:"severity"`
	Confirmed bool   `json:"confirmed"`
	Votes     int    `json:"votes"`
	Title     string `json:"title"`
	Claim     string `json:"claim"`
}

// Replay reads two Git trees and nothing from the working tree. Use a fresh
// standalone mirror. The base is the task's pinned pre-change revision.
func Replay(ctx context.Context, o ReplayOptions) (ReplayResult, error) {
	return replay(ctx, o, harness.Batch, func(ctx context.Context) (string, error) {
		key := os.Getenv("HEIMDALLM_API_KEY_FILE")
		if harness.CheckHeimdallmKey(key) != nil || harness.CheckFileOnly(ctx) != nil {
			return "", errors.New("live replay needs the file-only launcher and a configured Heimdallm provider")
		}
		return key, nil
	})
}

func replay(ctx context.Context, o ReplayOptions, launch batchLauncher, preflight func(context.Context) (string, error)) (r ReplayResult, err error) {
	if o.Context != "diff" && o.Context != "repository" ||
		o.Depth != "deep" && o.Depth != "standard" ||
		o.Team < 8 || o.Team > harness.MaxTeam(true) || o.Timeout <= 0 ||
		o.Budget <= 0 || math.IsInf(o.Budget, 0) || math.IsNaN(o.Budget) ||
		o.Claims && !o.Live || o.Live && len(o.Models) == 0 || harness.ValidateModels(o.Models) != nil {
		return r, errors.New("invalid replay settings")
	}
	if len(o.Base) != 40 || len(o.Head) != 40 || !commitRE.MatchString(o.Base) || !commitRE.MatchString(o.Head) ||
		strings.EqualFold(o.Base, o.Head) || harness.CheckCheckout(o.Dir) != nil {
		return r, errors.New("expected a fresh mirror and two full, distinct Git commit IDs")
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	base, head := strings.ToLower(o.Base), strings.ToLower(o.Head)
	tip, err := git(ctx, o.Dir, "", "rev-parse", "--verify", "HEAD")
	if err != nil || tip != head {
		return r, errors.New("mirror HEAD differs from replay head")
	}
	start := time.Now()
	r = ReplayResult{Base: base, Head: head, Context: o.Context, Depth: o.Depth, Team: o.Team, Models: o.Models, Status: "failed"}
	out := Outcome{Base: base, Head: head, Restricted: true}
	stage := "diff"
	defer func() {
		r.DurationMS = time.Since(start).Milliseconds()
		r.Workers, r.Turns, r.Cutoffs = out.Workers, out.ProviderTurns, out.Cutoffs
		r.CostUSD, r.InputTokens, r.OutputTokens = out.CostUSD, out.InputTokens, out.OutputTokens
		r.ReasoningTokens, r.Proposals = out.ReasoningTokens, out.proposals
		r.Sources, r.Coverage = out.Sources, out.Coverage
		if r.Coverage != nil {
			r.Coverage.Omissions = nil
		}
		if r.Status == "failed" || r.Coverage != nil && r.Coverage.Stop != "" {
			r.StoppedAt = stage
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
				r.Explanation = reviewTimeLimit
			case errors.Is(ctx.Err(), context.Canceled):
				r.Explanation = "The review was canceled."
			case r.Coverage != nil && r.Coverage.Stop == "Argus could not finish retrying a final check.":
				r.StoppedAt, r.Explanation = "retry", r.Coverage.Stop
			case r.Explanation == "":
				r.Explanation = "Argus could not finish this step."
			}
		}
	}()
	diff, contracts, err := (Config{replayDiffOnly: o.Context == "diff" || !o.Live}).readEdits(ctx, o.Dir, base, head, nil)
	if err != nil || len(diff.Files) == 0 {
		return r, errors.New("could not verify a changed tree")
	}
	stage = "workspace"
	dir, err := os.MkdirTemp("", "argus-replay-")
	if err != nil {
		return r, errors.New("could not create a replay workspace")
	}
	defer os.RemoveAll(dir)
	cfg := Config{Work: dir, Sleipnir: harness.FileOnlyBinary, FileOnly: true, Restricted: true, Team: o.Team, Depth: o.Depth, Models: o.Models,
		Timeout: o.Timeout, Budget: o.Budget, replayDiffOnly: o.Context == "diff"}
	stage = "map"
	mapping, err := codemap.Analyze(ctx, codemap.Request{
		Dir: o.Dir, CacheDir: filepath.Join(dir, "cache"), Installation: 1, RepositoryID: 1, Repo: "benchmark/project",
		Base: base, MergeBase: base, Head: head, RecentChanges: true,
		CaptureReviewLinks: func(g codemap.ReviewLinks) { cfg.reviewLinks = g },
		ExcludePattern:     func(p string) bool { return !cfg.reportPath(p) },
	})
	if err != nil {
		r.Explanation = codemap.Failure(err)
		return r, errors.New("could not verify the replay map")
	}
	out.Map = &mapping
	if !o.Live {
		_, c := planPasses(diff, batchPathBytes, mapping.EditLinks()...)
		c.publish(&out)
		r.Status = "planned"
		return r, nil
	}
	stage = "worker"
	cfg.HeimdallmKey, err = preflight(ctx)
	if err != nil {
		return r, err
	}
	stage = "review"
	rn := Runner{Cfg: cfg, contracts: contracts, Stage: func(name string) {
		switch name {
		case "search", "review", "synthesis":
			stage = name
		}
	}}
	report, err := rn.dispatchPasses(ctx, o.Dir, dir, base, webhook.Job{Head: head}, diff, &out, func(string) {}, assessInput, launch)
	if err != nil {
		var stopped *batchFailure
		if errors.As(err, &stopped) {
			r.Explanation = stopped.Error()
			return r, stopped
		}
		return r, errors.New("replay stopped before completion")
	}
	r.Status = "partial"
	if report != nil {
		if report.Phase == "done" && out.Coverage != nil && out.Coverage.Verified == out.Coverage.Paths && out.Coverage.Stop == "" {
			r.Status = "complete"
		}
		for _, f := range report.Findings {
			r.record(f, o.Claims)
		}
	}
	return r, nil
}

func (r *ReplayResult) record(f Finding, claims bool) {
	confirmed := f.Status == "confirmed"
	if confirmed {
		r.Confirmed++
	} else {
		r.Unconfirmed++
	}
	if !claims {
		return
	}
	// Never copy a quote, fix, trace, raw ballot or a model-supplied URL
	// into the export. Treat descriptions as untrusted data when judging.
	title, claim := strings.Join(strings.Fields(f.Title), " "), strings.Join(strings.Fields(f.Claim), " ")
	if f.Anchor == nil || !validCitePath(f.Anchor.File) || f.Anchor.Line < 1 ||
		strings.IndexFunc(title+claim, unsafeRune) >= 0 || sensitive.MatchString(title+" "+claim) ||
		externalURL.MatchString(f.Anchor.File+" "+title+" "+claim) {
		r.Withheld++
		return
	}
	r.Claims = append(r.Claims, ReplayClaim{File: f.Anchor.File, Line: f.Anchor.Line, Severity: f.Severity, Confirmed: confirmed, Votes: f.Confirms, Title: title, Claim: claim})
}
