package bench

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

// Keep each failed attempt for cost and reliability reporting. Retrying never
// replaces a completed observation and cannot pick the best score from repeats.
type attempt struct {
	score
	harness.Stats
	Diagnostics   *diagnostics    `json:"diagnostics,omitempty"`
	PanelStop     *panelStop      `json:"panel_stop,omitempty"`
	Rejected      *panelRejection `json:"panel_rejection,omitempty"`
	StartedAt     time.Time       `json:"started_at"`
	Seconds       float64         `json:"seconds"`
	Failure       string          `json:"failure,omitempty"`
	UsageKnown    bool            `json:"usage_known"`
	UsableWorkers *int            `json:"usable_workers,omitempty"`
	MapLimited    bool            `json:"map_limited,omitempty"`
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
	"panel_session", "panel_evidence", "panel_workers",
	"evidence_mode", "evidence_diff", "evidence_data", "evidence_job",
}

func (a arm) validFailure(code string, restricted bool) bool {
	return slices.Contains(failures, code) && (a.panel() || !strings.HasPrefix(code, "panel_")) &&
		(restricted || !strings.HasPrefix(code, "evidence_"))
}

func (a archive) validate() error {
	p := a.Plan
	if p.Assessment != review.AssessmentVersion(p.Restricted) || p.Protocol != protocol || p.Model != harness.Model || p.Effort != harness.Effort || p.Version != harness.Version {
		return errors.New("benchmark runtime changed: compare historical counters or use a fresh output directory")
	}
	return a.validateCounters()
}

var (
	metadataRE   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./:+-]{0,127}$`)
	assessmentRE = regexp.MustCompile(`^argus-readonly/v[0-9]{1,6}$`)
	protocolRE   = regexp.MustCompile(`^argus-bench/v[0-9]{1,6}$`)
	releaseRE    = regexp.MustCompile(`^v[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)
)

func versionsOK(assessment, protocol, release string) bool {
	return assessmentRE.MatchString(assessment) && protocolRE.MatchString(protocol) && releaseRE.MatchString(release)
}

// validateCounters checks saved measurements independent of the current
// prompt version. Only offline reporting may consume a historical version.
func (a archive) validateCounters() error {
	p := a.Plan
	invalid := errors.New("invalid benchmark checkpoint")
	if !versionsOK(p.Assessment, p.Protocol, p.Version) || !metadataRE.MatchString(p.Model) || !metadataRE.MatchString(p.Effort) {
		return invalid
	}
	if p.Restricted && !p.FileOnly || p.Corpus != digest(p.Samples) || len(p.Samples) < 1 || len(p.Samples) > maxCases ||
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
	pairs := map[string]sample{}
	for _, s := range p.Samples {
		if !labelRE.MatchString(s.ID) || seen[s.ID] || !labelRE.MatchString(s.Pair) || !validStratum(s.Split, s.Suite, s.Language) ||
			s.Expected < 0 || s.Expected > 16 || !hexDigest.MatchString(s.Digest) || (s.Image == "") != p.FileOnly ||
			(harness.Config{Team: 8, Depth: "standard", Image: s.Image, FileOnly: p.FileOnly}).Validate() != nil {
			return invalid
		}
		// Explicit -cases and odd limits may select just one half of a
		// family. A second entry must be its matched control or regression.
		if other, ok := pairs[s.Pair]; ok {
			if other.ID == "" || (s.Expected == 0) == (other.Expected == 0) ||
				s.Split != other.Split || s.Suite != other.Suite || s.Language != other.Language {
				return invalid
			}
			pairs[s.Pair] = sample{} // family is complete
		} else {
			pairs[s.Pair] = s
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
			if x.Rejected != nil && (x.Failure != "panel_workers" || !x.Rejected.valid(t.arm.Team)) {
				return invalid
			}
			if x.PanelStop != nil && (x.Failure != "panel_session" || !(*harness.PanelFailure)(x.PanelStop).Valid()) {
				return invalid
			}
			if x.MapLimited && (!p.Restricted || !t.arm.Impact) {
				return invalid
			}
			if x.UsableWorkers != nil && (x.Failure != "worker_answers" || *x.UsableWorkers < 0 || *x.UsableWorkers >= t.arm.Team) {
				return invalid
			}
			if x.StartedAt.IsZero() || !finite(x.Seconds) || x.Seconds < 0 || x.Seconds > 86400 ||
				min(x.InputTokens, x.OutputTokens, x.Workers, x.Steps, x.CacheReads) < 0 || x.Workers > 1000 ||
				x.UsageKnown && (x.Error || min(x.Steps, x.InputTokens, x.OutputTokens) < 1) ||
				max(x.InputTokens, x.OutputTokens, x.Workers, x.Steps, x.CacheReads) > 1<<30 ||
				!finite(x.CostUSD) || !finite(x.ListUSD) || x.CostUSD < 0 || x.ListUSD < 0 || x.CostUSD > 1e9 || x.ListUSD > 1e9 {
				return invalid
			}
			switch {
			case x.Failure != "":
				if !t.arm.validFailure(x.Failure, p.Restricted) || x.score != (score{}) || x.Diagnostics != nil {
					return invalid
				}
			case t.arm.panel() && x.Workers != t.arm.Team:
				return invalid
			case i != len(trials)-1 || !x.score.valid(t.sample.Expected) || !x.UsageKnown || x.Stats.Check(t.arm.Team) != nil:
				return invalid
			case x.Diagnostics != nil && !x.Diagnostics.valid(x.score):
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
	b, err := readRegular(root, filepath.Base(path), maxSummaryBytes)
	if err != nil {
		return Summary{}, err
	}
	return DecodeSummary(b)
}
