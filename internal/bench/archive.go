package bench

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/anemos-labs/reviewer/internal/harness"
	"github.com/anemos-labs/reviewer/internal/review"
)

// Keep each failed attempt for cost and reliability reporting. Retrying never
// replaces a completed observation and cannot pick the best score from repeats.
type attempt struct {
	score
	harness.Stats
	StartedAt     time.Time `json:"started_at"`
	Seconds       float64   `json:"seconds"`
	Failure       string    `json:"failure,omitempty"`
	UsageKnown    bool      `json:"usage_known"`
	UsableWorkers *int      `json:"usable_workers,omitempty"`
}

const maxAttempts = 3

type archive struct {
	Plan   plan                 `json:"plan"`
	Trials map[string][]attempt `json:"trials"`
}

func (a archive) completed(t task) (attempt, bool) {
	trials := a.Trials[t.key()]
	if len(trials) == 0 {
		return attempt{}, false
	}
	last := trials[len(trials)-1]
	return last, last.Failure == ""
}

var hexDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

var failures = []string{
	"interrupted", "timeout", "workspace", "checkout", "map",
	"run", "stream", "subscription", "workers", "report", "report_identity", "invalid_anchor",
	"coordinator_answer", "worker_answers", "credentials", "cli", "missing_result", "model_drift", "unfinished", "diff",
	"incomplete_report", "inconsistent_report", "cleanup",
}

func (a archive) validate() error {
	p := a.Plan
	if p.Assessment != review.AssessmentVersion || p.Protocol != protocol || p.Model != harness.Model || p.Effort != harness.Effort || p.Version != harness.Version {
		return errors.New("benchmark runtime changed: compare historical counters or use a fresh output directory")
	}
	return a.validateCounters()
}

var metadataRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./:+-]{0,127}$`)

// validateCounters checks saved measurements independent of the current
// prompt version. Only comparison mode may consume a historical version.
func (a archive) validateCounters() error {
	p := a.Plan
	invalid := errors.New("invalid benchmark checkpoint")
	for _, v := range []string{p.Assessment, p.Protocol, p.Model, p.Effort, p.Version} {
		if !metadataRE.MatchString(v) {
			return invalid
		}
	}
	if p.Corpus != digest(p.Samples) || len(p.Samples) < 1 || len(p.Samples) > maxCases ||
		len(p.Arms) < 1 || len(p.Arms) > len(arms) || p.Repeat < 1 || p.Repeat > 20 ||
		p.Timeout < time.Second || p.Timeout > 6*time.Hour || !finite(p.BudgetUSD) || p.BudgetUSD <= 0 || p.BudgetUSD > 1000 ||
		len(p.Samples)*len(p.Arms)*p.Repeat > maxTrials || a.Trials == nil {
		return invalid
	}
	for i, arm := range p.Arms {
		if !slices.Contains(arms, arm) || slices.Contains(p.Arms[:i], arm) {
			return invalid
		}
	}
	seen := map[string]bool{}
	for _, s := range p.Samples {
		if !labelRE.MatchString(s.ID) || seen[s.ID] || !labelRE.MatchString(s.Pair) || !labelRE.MatchString(s.Suite) ||
			(s.Split != "dev" && s.Split != "holdout") || !slices.Contains([]string{"go", "javascript", "python"}, s.Language) ||
			s.Expected < 0 || s.Expected > 16 || !hexDigest.MatchString(s.Digest) || s.Image == "" ||
			(harness.Config{Team: 8, Depth: "standard", Image: s.Image}).Validate() != nil {
			return invalid
		}
		seen[s.ID] = true
	}
	n := 0
	for _, t := range p.tasks() {
		trials, exists := a.Trials[t.key()]
		if !exists {
			continue
		}
		n++
		if len(trials) == 0 || len(trials) > maxAttempts {
			return invalid
		}
		for i, x := range trials {
			if x.UsableWorkers != nil && (x.Failure != "worker_answers" || *x.UsableWorkers < 0 || *x.UsableWorkers >= t.arm.Team) {
				return invalid
			}
			if x.StartedAt.IsZero() || !finite(x.Seconds) || x.Seconds < 0 || x.Seconds > 86400 ||
				min(x.InputTokens, x.OutputTokens, x.Workers, x.Steps, x.CacheReads) < 0 ||
				max(x.InputTokens, x.OutputTokens, x.Workers, x.Steps, x.CacheReads) > 1<<30 ||
				!finite(x.CostUSD) || !finite(x.ListUSD) || x.CostUSD < 0 || x.ListUSD < 0 || x.CostUSD > 1e9 || x.ListUSD > 1e9 {
				return invalid
			}
			switch {
			case x.Failure != "":
				if !slices.Contains(failures, x.Failure) || x.score != (score{}) {
					return invalid
				}
			case i != len(trials)-1 || !x.score.valid(t.sample.Expected) || !x.UsageKnown || x.Stats.Check(t.arm.Team) != nil:
				return invalid
			}
		}
	}
	if n != len(a.Trials) {
		return invalid
	}
	return nil
}

func loadArchive(root *os.Root) (archive, error) {
	a, err := readCounters(root)
	if err != nil {
		return archive{}, err
	}
	return a, a.validate()
}

func readCounters(root *os.Root) (archive, error) {
	var a archive
	b, err := readRegular(root, "results.json", 32<<20)
	if err != nil {
		return a, err
	}
	if decode(b, &a) != nil {
		return a, errors.New("invalid benchmark checkpoint JSON")
	}
	return a, nil
}

func atomicWrite(root *os.Root, name string, b []byte) error {
	tmp := ".next-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

func saveJSON(root *os.Root, name string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(root, name, append(b, '\n'))
}

// lockDirectory is a kernel-held advisory lock, released when a process dies.
// One operator cannot accidentally pay for the same output matrix twice.
func lockDirectory(root *os.Root) (*os.File, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		return nil, errors.New("benchmark output directory is already locked or locking is unavailable")
	}
	return dir, nil
}

// ReadSummary reads the complete path to a summary.json, without reading
// trial directories or raw model output. A failed read never returns a
// partially populated dashboard.
func ReadSummary(path string) (Summary, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return Summary{}, err
	}
	defer root.Close()
	b, err := readRegular(root, filepath.Base(path), 4<<20)
	if err != nil {
		return Summary{}, err
	}
	var s Summary
	if decode(b, &s) != nil || s.Assessment != review.AssessmentVersion || s.Protocol != protocol || s.Model != harness.Model || s.Effort != harness.Effort ||
		s.Version != harness.Version || s.GeneratedAt.IsZero() || !hexDigest.MatchString(s.PlanID) ||
		!hexDigest.MatchString(s.Corpus) || s.Planned < 1 || s.Planned > maxTrials || len(s.Configs) < 1 || len(s.Configs) > len(arms) ||
		len(s.Breakdown) > maxCases*len(arms) || len(s.Comparisons) > 6 {
		return Summary{}, errors.New("invalid benchmark summary")
	}
	var planned, completed, failed, retries int
	byID := make(map[string]Metrics)
	for _, m := range s.Configs {
		if err := m.validate(); err != nil {
			return Summary{}, err
		}
		if _, seen := byID[m.ID]; seen || m.Planned*len(s.Configs) != s.Planned {
			return Summary{}, errors.New("inconsistent benchmark arms")
		}
		byID[m.ID] = m
		planned += m.Planned
		completed += m.Completed
		failed += m.Failed
		retries += m.Retries
	}
	if planned != s.Planned || completed != s.Completed || failed != s.Failed || retries != s.Retries {
		return Summary{}, errors.New("inconsistent benchmark totals")
	}
	for _, b := range s.Breakdown {
		if b.Metrics.validate() != nil || byID[b.ID].ID == "" || !labelRE.MatchString(b.Suite) ||
			!slices.Contains([]string{"go", "python", "javascript"}, b.Language) || (b.Split != "dev" && b.Split != "holdout") {
			return Summary{}, errors.New("invalid benchmark breakdown")
		}
	}
	for _, c := range s.Comparisons {
		left, right := byID[c.Left], byID[c.Right]
		if left.ID == "" || right.ID == "" || c.Left == c.Right || c.Pairs != c.Wins+c.Ties+c.Losses ||
			min(c.Wins, c.Ties, c.Losses, c.Excluded, c.Clusters) < 0 || max(c.Wins, c.Ties, c.Losses, c.Excluded, c.Clusters) > left.Planned ||
			c.Pairs+c.Excluded != left.Planned || c.Pairs > min(left.Completed, right.Completed) || c.Clusters > c.Pairs ||
			(c.Pairs > 0) != (c.DeltaF1 != nil) || (c.Pairs > 0) != (c.DeltaSeconds != nil) ||
			(c.Clusters > 1) != (c.Low95 != nil) || (c.Clusters > 1) != (c.High95 != nil) ||
			c.DeltaF1 != nil && (*c.DeltaF1 < -1 || *c.DeltaF1 > 1) ||
			c.Low95 != nil && (*c.Low95 < -1 || *c.High95 > 1 || *c.Low95 > *c.High95) {
			return Summary{}, errors.New("invalid benchmark comparison")
		}
	}
	return s, nil
}

func (m Metrics) validate() error {
	if !slices.Contains(arms, m.arm) || m.Planned < 1 || m.Planned > maxTrials ||
		min(m.Completed, m.Failed, m.Retries, m.Attempts, m.ControlCases, m.FalseAlarms, m.WorkerMin, m.CompleteTwins, m.PassingTwins) < 0 ||
		max(m.Completed, m.Failed, m.Retries, m.Attempts) > maxAttempts*m.Planned || m.Completed+m.Failed > m.Planned ||
		m.Attempts != m.Completed+m.Failed+m.Retries || m.Completed > 0 && m.WorkerMin < m.Team ||
		m.ControlCases > m.Completed || m.FalseAlarms > m.ControlCases || m.PassingTwins > m.CompleteTwins || m.CompleteTwins > m.Completed/2 {
		return errors.New("invalid benchmark coverage")
	}
	var failed int
	for k, n := range m.Failures {
		if !slices.Contains(failures, k) || n < 1 || n > m.Attempts {
			return errors.New("invalid benchmark failure counter")
		}
		failed += n
	}
	if failed != m.Failed+m.Retries || m.MissingUsage < 0 || m.MissingUsage > failed ||
		min(m.InputTokens, m.OutputTokens) < 0 || min(m.CostUSD, m.ListUSD) < 0 ||
		(m.MedianSeconds != nil) != (m.Completed > 0) || (m.P95Seconds != nil) != (m.Completed > 0) ||
		m.MedianSeconds != nil && (*m.MedianSeconds < 0 || *m.P95Seconds < *m.MedianSeconds || *m.P95Seconds > 86400) {
		return errors.New("invalid benchmark usage")
	}
	tp, fp, fn := m.TruePositives, m.FalsePositives, m.FalseNegatives
	if min(tp, fp, fn, m.TextMatches, m.Duplicates, m.Unproven, m.PlannedLabels) < 0 ||
		max(tp, fp, fn, m.TextMatches, m.Duplicates, m.Unproven) > maxFindings*m.Completed ||
		m.PlannedLabels > 16*m.Planned || tp+fn > m.PlannedLabels || m.Duplicates > fp ||
		m.TextMatches < tp || m.TextMatches > min(tp+fp, tp+fn) || m.FalseAlarms > fp {
		return errors.New("invalid benchmark score")
	}
	expected := m
	expected.rates()
	for _, pair := range [][2]*float64{
		{m.Precision, expected.Precision}, {m.Recall, expected.Recall}, {m.RecallFloor, expected.RecallFloor},
		{m.F1, expected.F1}, {m.LocationAccuracy, expected.LocationAccuracy},
		{m.CleanFalseAlarmRate, expected.CleanFalseAlarmRate}, {m.TwinPassRate, expected.TwinPassRate},
	} {
		got, want := pair[0], pair[1]
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			return errors.New("inconsistent benchmark ratio")
		}
	}
	return nil
}
