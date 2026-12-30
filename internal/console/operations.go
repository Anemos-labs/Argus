package console

import (
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
)

// Operations groups the same retained PR attempts at each navigation level.
// Only lookup keys identify scopes. Cards never carry catalog metadata.
type Operations struct {
	All           OperationScorecard            `json:"all"`
	Organizations map[string]OperationScorecard `json:"organizations"`
	Projects      map[string]OperationScorecard `json:"projects"`
}

type OperationScorecard struct {
	Attempts        int                `json:"attempts"`
	Completed       int                `json:"completed"`
	Partial         int                `json:"partial"`
	Failed          int                `json:"failed"`
	Canceled        int                `json:"canceled"`
	Skipped         int                `json:"skipped"`
	Unavailable     int                `json:"unavailable"`
	RepeatAttempts  int                `json:"repeatAttempts"`
	RevisionSamples int                `json:"revisionSamples"`
	Queue           OperationTiming    `json:"queue"`
	Completion      OperationTiming    `json:"completion"`
	Execution       OperationTiming    `json:"execution"`
	Checks          OperationChecks    `json:"checks"`
	Providers       OperationProviders `json:"providers"`
}

type OperationTiming struct {
	Samples  int      `json:"samples"`
	MedianMs *float64 `json:"medianMs"`
	P95Ms    *float64 `json:"p95Ms"`
}

type OperationChecks struct {
	Reported       int `json:"reported"`
	Success        int `json:"success"`
	Neutral        int `json:"neutral"`
	Failure        int `json:"failure"`
	ActionRequired int `json:"actionRequired"`
	Canceled       int `json:"canceled"`
}

type OperationProviders struct {
	Astra     OperationUsage `json:"astra"`
	Heimdallm OperationUsage `json:"heimdallm"`
}

type OperationUsage struct {
	Started      int      `json:"started"`
	UsageSamples int      `json:"usageSamples"`
	InputTokens  *int64   `json:"inputTokens"`
	OutputTokens *int64   `json:"outputTokens"`
	CostSamples  int      `json:"costSamples"`
	CostUSD      *float64 `json:"costUsd"`
}

type operationSeries struct {
	card                         OperationScorecard
	queue, execution, completion []float64
}

type operationRevision struct {
	project, head, base, ref string
	number                   int
}

// operationScorecards reads an immutable catalog snapshot in admission order.
// The newest eligible finish is stable across polls, including empty samples.
func operationScorecards(projects []Project, runs []Run) (Operations, *time.Time) {
	type scope struct {
		repo    string
		project *operationSeries
		owner   *operationSeries
	}
	var all operationSeries
	scopes := make(map[string]scope)
	owners := make(map[string]*operationSeries)
	for i := range projects {
		p := &projects[i]
		if len(scopes) == maxProjects {
			break
		}
		if p.Installation <= 0 || p.RepositoryID <= 0 || p.ID != projectID(p.Installation, p.RepositoryID) ||
			!github.ValidRepo(p.Repo) || scopes[p.ID].project != nil {
			continue
		}
		owner, _, _ := strings.Cut(p.Repo, "/")
		if owners[owner] == nil {
			owners[owner] = new(operationSeries)
		}
		scopes[p.ID] = scope{p.Repo, new(operationSeries), owners[owner]}
	}

	var sampleAt *time.Time
	seen := make(map[string]bool)
	revisions := make(map[operationRevision]bool)
	for i := range runs {
		if all.card.Attempts == maxHistory {
			break
		}
		r := &runs[i]
		s, ok := scopes[r.ProjectID]
		if !ok || r.Number <= 0 || r.FinishedAt == nil || r.ID == "" || len(r.ID) > 128 ||
			seen[r.ID] || !github.ValidRepo(r.Repo) || !strings.EqualFold(r.Repo, s.repo) {
			continue
		}
		seen[r.ID] = true
		if operationTime(r.FinishedAt) && (sampleAt == nil || r.FinishedAt.After(*sampleAt)) {
			at := r.FinishedAt.UTC()
			sampleAt = &at
		}

		// A repeat is observable only within the same retained PR revision.
		// The worker's internal retries are absent from this history.
		key, known := retainedRevision(r)
		repeat := known && revisions[key]
		if known {
			revisions[key] = true
		}
		series := []*operationSeries{&all, s.owner, s.project}
		for _, group := range series {
			group.observe(r, known, repeat)
		}
		observeProvider(r, series)
	}

	out := Operations{
		All:           all.summary(),
		Organizations: make(map[string]OperationScorecard, len(owners)),
		Projects:      make(map[string]OperationScorecard, len(scopes)),
	}
	for owner, series := range owners {
		out.Organizations[owner] = series.summary()
	}
	for id, s := range scopes {
		out.Projects[id] = s.project.summary()
	}
	return out, sampleAt
}

func retainedRevision(r *Run) (operationRevision, bool) {
	if !feedbackHead.MatchString(r.Head) || len(r.Head) != len(r.Base) || !feedbackHead.MatchString(r.Base) ||
		strings.Trim(r.Head, "0") == "" || strings.Trim(r.Base, "0") == "" ||
		r.BaseRef == "" || len(r.BaseRef) > 1024 || strings.IndexFunc(r.BaseRef, func(c rune) bool { return c <= ' ' || c == 127 }) >= 0 {
		return operationRevision{}, false
	}
	return operationRevision{r.ProjectID, strings.ToLower(r.Head), strings.ToLower(r.Base), r.BaseRef, r.Number}, true
}

func (s *operationSeries) observe(r *Run, known, repeat bool) {
	c := &s.card
	c.Attempts++
	if known {
		c.RevisionSamples++
	}
	if repeat {
		c.RepeatAttempts++
	}
	switch r.Status {
	case "completed":
		c.Completed++
		s.completion = operationInterval(s.completion, &r.CreatedAt, r.FinishedAt)
	case "partial":
		c.Partial++
	case "failed":
		c.Failed++
	case "canceled":
		c.Canceled++
	case "skipped":
		c.Skipped++
	default:
		c.Unavailable++
	}

	switch r.GateConclusion {
	case "success":
		c.Checks.Success++
	case "neutral":
		c.Checks.Neutral++
	case "failure":
		c.Checks.Failure++
	case "action_required":
		c.Checks.ActionRequired++
	case "cancelled":
		c.Checks.Canceled++
	}
	if !operationTime(r.StartedAt) {
		return
	}
	if !operationTime(r.FinishedAt) || !r.StartedAt.After(*r.FinishedAt) {
		s.queue = operationInterval(s.queue, &r.CreatedAt, r.StartedAt)
	}
	if r.Status == "completed" && (!operationTime(&r.CreatedAt) || !r.StartedAt.Before(r.CreatedAt)) {
		s.execution = operationInterval(s.execution, r.StartedAt, r.FinishedAt)
	}
}

// A run records the roster at dispatch. Attribute it once for all scopes
// without consulting the project's current provider settings.
func observeProvider(r *Run, series []*operationSeries) {
	if !operationTime(r.StartedAt) || r.Panel && len(r.Models) > 0 || harness.ValidateModels(r.Models) != nil {
		return
	}
	for _, group := range series {
		if len(r.Models) == 0 {
			group.card.Providers.Astra.observe(r)
		} else {
			group.card.Providers.Heimdallm.observe(r)
		}
	}
}

func (u *OperationUsage) observe(r *Run) {
	u.Started++
	// Bound every observation so sums fit exactly in browser integer fields.
	// Top-level counters already include every team in a panel or roster.
	const limit = (1<<53 - 1) / maxHistory
	in, out := int64(r.InputTokens), int64(r.OutputTokens)
	paired := in > 0 && in <= limit && out > 0 && out <= limit
	if paired {
		if u.InputTokens == nil {
			u.InputTokens, u.OutputTokens = new(int64), new(int64)
		}
		*u.InputTokens += in
		*u.OutputTokens += out
		u.UsageSamples++
	}

	// An interrupted stream may record token counts without its billing
	// result. Its default zero cannot establish an observed zero charge.
	if r.CostUSD > 0 && r.CostUSD <= limit || r.CostUSD == 0 && paired && r.Status == "completed" {
		if u.CostUSD == nil {
			u.CostUSD = new(float64)
		}
		*u.CostUSD += r.CostUSD
		u.CostSamples++
	}
}

func operationTime(t *time.Time) bool {
	if t == nil || t.IsZero() {
		return false
	}
	y := t.UTC().Year()
	return y >= 1 && y <= 9999
}

func operationInterval(dst []float64, start, finish *time.Time) []float64 {
	if !operationTime(start) || !operationTime(finish) {
		return dst
	}
	d := finish.Sub(*start)
	if d < 0 || !start.Add(d).Equal(*finish) { // Reject saturated time.Sub values.
		return dst
	}
	return append(dst, float64(d)/float64(time.Millisecond))
}

func (s *operationSeries) summary() OperationScorecard {
	c := s.card
	c.Queue = operationTiming(s.queue)
	c.Completion = operationTiming(s.completion)
	c.Execution = operationTiming(s.execution)
	checks := &c.Checks
	checks.Reported = checks.Success + checks.Neutral + checks.Failure + checks.ActionRequired + checks.Canceled
	return c
}

// Take the arithmetic midpoint for even medians and nearest rank for p95.
// Sorting is confined to the private series, never the shared catalog.
func operationTiming(ms []float64) OperationTiming {
	n := len(ms)
	if n == 0 {
		return OperationTiming{}
	}
	slices.Sort(ms)
	median := (ms[(n-1)/2] + ms[n/2]) / 2
	p95 := ms[(95*n+99)/100-1]
	return OperationTiming{Samples: n, MedianMs: &median, P95Ms: &p95}
}
