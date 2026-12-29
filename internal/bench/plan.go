package bench

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

const protocol = "argus-bench/v1"
const maxTrials = 4096
const defaultBinary = "sleipnir"

// FileOnlyRuntime marks reports created with the pinned file-only launcher.
// Omitting runtime retains the historical Docker report format and IDs.
const FileOnlyRuntime = "file-only"

// EvidenceOnlyRuntime marks restricted file-only workers that receive a
// bounded evidence package in an empty workspace.
const EvidenceOnlyRuntime = "evidence-only"

// Options describe one immutable benchmark matrix. A second invocation with
// the same matrix resumes it. A changed protocol or corpus needs a fresh Out.
type Options struct {
	Corpus, Out, Work, Binary, ChatGPTFile, Image   string
	Split, Suite, Cases, Configs                    string
	Repeat, Limit, Parallel, StopAfterFailures      int
	MaxNewTrials                                    int // per invocation, includes retries, zero for no extra cap
	Timeout, WallTimeout                            time.Duration
	BudgetUSD                                       float64
	Live, Report, RetryFailed, FileOnly, Restricted bool
	Gate                                            Gate
	// Optional dispatch preconditions for this invocation only. With a
	// plan ID set, an empty checkpoint ID requires a fresh output.
	ExpectedPlanID, ExpectedCheckpointID string
}

// Gate checks quality, latency and efficiency after checking coverage.
// A negative threshold skips the corresponding metric.
type Gate struct {
	MinPrecision, MinRecall, MinF1, MinTwinPass, MaxControlFPR float64
	MaxP95Seconds, MaxTokensPerCompletion                      float64
	MaxRetries                                                 int
}

// Defaults validates only. A live run always needs an explicit opt-in.
func Defaults() Options {
	return Options{
		Corpus: "benchmarks/fixtures", Out: "argus-benchmark", Binary: defaultBinary,
		Split: "dev", Configs: "A,B,C", Repeat: 1, Parallel: 1, StopAfterFailures: 3,
		Timeout: 20 * time.Minute, WallTimeout: 2 * time.Hour, BudgetUSD: 4,
		Gate: Gate{
			MinPrecision: -1, MinRecall: -1, MinF1: -1, MinTwinPass: -1, MaxControlFPR: -1,
			MaxP95Seconds: -1, MaxTokensPerCompletion: -1, MaxRetries: -1,
		},
	}
}

type arm struct {
	ID     string `json:"id"`
	Depth  string `json:"depth"`
	Team   int    `json:"team"`
	Impact bool   `json:"impact"`
}

// The ID binds both panel factors. Deriving them here keeps the serialized
// arms and matrix identities of earlier experiments byte-for-byte stable.
func (a arm) calibrated() bool { return a.ID == "F" || a.ID == "H" }
func (a arm) balanced() bool   { return a.ID == "G" || a.ID == "H" }
func (a arm) panel() bool      { return a.ID == "E" || a.calibrated() || a.balanced() }

func pairCount(n int) int { return n * (n - 1) / 2 }

var arms = []arm{
	{"A", "survey", 8, false},
	{"B", "standard", 8, false},
	{"C", "deep", 8, false},
	{"D", "standard", 8, true},
	{"E", "standard", 8, true},
	{"F", "standard", 8, true},
	{"G", "standard", 8, true},
	{"H", "standard", 8, true},
}

// ConfigIDs returns the supported configuration IDs in canonical order.
// Callers may modify the result without changing the planner or defaults.
func ConfigIDs() []string {
	ids := make([]string, len(arms))
	for i, a := range arms {
		ids[i] = a.ID
	}
	return ids
}

type sample struct {
	ID       string `json:"id"`
	Pair     string `json:"pair"`
	Suite    string `json:"suite"`
	Split    string `json:"split"`
	Language string `json:"language"`
	Expected int    `json:"expected"`
	Digest   string `json:"digest"`
	Image    string `json:"image"`
}

type plan struct {
	Assessment string        `json:"assessment"`
	Protocol   string        `json:"protocol"`
	Model      string        `json:"model"`
	Effort     string        `json:"effort"`
	Version    string        `json:"sleipnir_version"`
	Corpus     string        `json:"corpus"`
	Arms       []arm         `json:"arms"`
	Samples    []sample      `json:"samples"`
	Repeat     int           `json:"repeat"`
	BudgetUSD  float64       `json:"budget_usd"`
	Timeout    time.Duration `json:"timeout_ns"`
	FileOnly   bool          `json:"file_only,omitempty"`
	Restricted bool          `json:"restricted,omitempty"`
}

func (p plan) runtime() string {
	if p.Restricted {
		return EvidenceOnlyRuntime
	}
	if p.FileOnly {
		return FileOnlyRuntime
	}
	return ""
}

func (o Options) binary() string {
	if o.FileOnly {
		return harness.FileOnlyBinary
	}
	return o.Binary
}

type task struct {
	arm    arm
	sample sample
	round  int
}

func (t task) key() string { return t.arm.ID + "/" + t.sample.ID + "/" + strconv.Itoa(t.round) }

// Rotate the first variant within each matched block. Every selected arm sees
// the same cases in each round. Scheduling order never depends on a score.
func (p plan) tasks() []task {
	tasks := make([]task, 0, len(p.Arms)*len(p.Samples)*p.Repeat)
	for round := 1; round <= p.Repeat; round++ {
		for i, c := range p.Samples {
			for j := range p.Arms {
				a := p.Arms[(i+j+round-1)%len(p.Arms)]
				tasks = append(tasks, task{a, c, round})
			}
		}
	}
	return tasks
}

func (o Options) validate() error {
	if o.Live && o.Report || o.RetryFailed && !o.Live {
		return errors.New("choose either -live or -report, and use -retry-failed only with -live")
	}
	if o.Out == "" || o.Corpus == "" || o.Binary == "" {
		return errors.New("output, corpus and binary cannot be empty")
	}
	if o.Restricted && !o.FileOnly {
		return errors.New("restricted evidence-only reviews require -file-only")
	}
	if o.FileOnly {
		if o.Image != "" {
			return errors.New("file-only workers cannot select a Docker image")
		}
		if o.Binary != defaultBinary && o.Binary != harness.FileOnlyBinary {
			return errors.New("file-only workers require the pinned Sleipnir executable")
		}
	}
	if o.Parallel < 1 || o.Parallel > 3 || o.Repeat < 1 || o.Repeat > 20 || o.Limit < 0 || o.Limit > maxCases || o.StopAfterFailures < 1 {
		return errors.New("expected parallel 1..3, repeat 1..20, limit 0..256, positive failure limit")
	}
	if o.MaxNewTrials < 0 {
		return errors.New("max-new-trials must be nonnegative")
	}
	if o.ExpectedPlanID == "" && o.ExpectedCheckpointID != "" {
		return errors.New("expected checkpoint ID requires an expected plan ID")
	}
	if o.ExpectedPlanID != "" && !hexDigest.MatchString(o.ExpectedPlanID) ||
		o.ExpectedCheckpointID != "" && !hexDigest.MatchString(o.ExpectedCheckpointID) {
		return errors.New("expected benchmark IDs must be lowercase SHA-256 digests")
	}
	if o.Timeout < time.Second || o.Timeout > 6*time.Hour || o.WallTimeout < time.Second || o.WallTimeout > 24*time.Hour ||
		!finite(o.BudgetUSD) || o.BudgetUSD <= 0 || o.BudgetUSD > 1000 {
		return errors.New("expected per-trial timeout 1s..6h, wall timeout 1s..24h, finite budget in (0,1000]")
	}
	for _, v := range []float64{o.Gate.MinPrecision, o.Gate.MinRecall, o.Gate.MinF1, o.Gate.MinTwinPass, o.Gate.MaxControlFPR} {
		if !finite(v) || (v != -1 && (v < 0 || v > 1)) {
			return errors.New("gate thresholds must be -1 (off) or fractions between 0 and 1")
		}
		if v >= 0 && !o.Live && !o.Report {
			return errors.New("quality gates require -live or -report")
		}
	}
	for _, v := range []float64{o.Gate.MaxP95Seconds, o.Gate.MaxTokensPerCompletion, float64(o.Gate.MaxRetries)} {
		if !finite(v) || v < 0 && v != -1 {
			return errors.New("resource thresholds must be -1 (off) or nonnegative")
		}
		if v >= 0 && !o.Live && !o.Report {
			return errors.New("resource gates require -live or -report")
		}
	}
	if !slices.Contains([]string{"dev", "holdout", "all"}, o.Split) {
		return errors.New("split must be dev, holdout or all")
	}
	if err := (harness.Config{Team: 8, Depth: "standard", Image: o.Image, FileOnly: o.FileOnly, EvidenceOnly: o.Restricted}).Validate(); err != nil {
		return err
	}
	return nil
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func (o Options) selectCases(all []fixture) ([]fixture, error) {
	pick := map[string]bool{}
	if o.Cases != "" {
		for _, part := range strings.Split(o.Cases, ",") {
			id := strings.TrimSpace(part)
			if pick[id] || !labelRE.MatchString(id) {
				return nil, errors.New("invalid or duplicate case ID")
			}
			pick[id] = true
		}
	}
	var out []fixture
	for _, c := range all {
		if o.Split != "all" && c.Split != o.Split || o.Suite != "" && o.Suite != c.Suite || o.Cases != "" && !pick[c.ID] {
			continue
		}
		out = append(out, c)
		delete(pick, c.ID)
	}
	if len(pick) > 0 {
		return nil, errors.New("case IDs outside the selected suite or split")
	}
	if len(out) == 0 {
		return nil, errors.New("no matching cases")
	}
	if o.Limit > 0 && o.Limit < len(out) {
		out = out[:o.Limit]
	}
	return out, nil
}

// PlanID binds selections, labels, snapshots, harness version, review policy,
// budget and timeout to the exact matrix. It neither writes files nor starts
// a process. Concurrency, wall timeout and MaxNewTrials can change on resume.
func PlanID(o Options) (string, error) {
	if err := o.validate(); err != nil {
		return "", err
	}
	p, _, err := o.prepareMatrix()
	if err != nil {
		return "", err
	}
	return digest(p), nil
}

// Preview returns the empty dashboard for an upcoming matrix. It reads
// synthetic fixtures only, never starts a model and never touches the output.
func Preview(o Options) (Summary, error) {
	if err := o.validate(); err != nil {
		return Summary{}, err
	}
	p, _, err := o.prepareMatrix()
	if err != nil {
		return Summary{}, err
	}
	return (archive{Plan: p}).summarize(time.Now()), nil
}

func (o Options) prepareMatrix() (plan, []fixture, error) {
	all, err := loadCorpus(o.Corpus)
	if err != nil {
		return plan{}, nil, err
	}
	cases, err := o.selectCases(all)
	if err != nil {
		return plan{}, nil, err
	}
	p, err := o.matrix(cases)
	return p, cases, err
}

func (o Options) matrix(cases []fixture) (plan, error) {
	p := plan{Assessment: review.AssessmentVersion(o.Restricted), Protocol: protocol, Model: harness.Model, Effort: harness.Effort, Version: harness.Version, Repeat: o.Repeat, BudgetUSD: o.BudgetUSD, Timeout: o.Timeout, FileOnly: o.FileOnly, Restricted: o.Restricted}
	for _, part := range strings.Split(o.Configs, ",") {
		id := strings.TrimSpace(part)
		idx := slices.IndexFunc(arms, func(a arm) bool { return a.ID == id })
		if idx < 0 || slices.Contains(p.Arms, arms[idx]) {
			return p, errors.New("configs must be unique members of " + strings.Join(ConfigIDs(), ","))
		}
		// Panel divides the per-trial ceiling among all workers plus the
		// coordinator and rounds down to whole millionths of a dollar.
		if arms[idx].panel() && o.BudgetUSD/float64(arms[idx].Team+1)*1e6 < 1 {
			return p, errors.New("panel budget is too small for a positive share per session")
		}
		p.Arms = append(p.Arms, arms[idx])
	}
	for _, c := range cases {
		image := o.Image
		if !o.FileOnly && image == "" {
			image = map[string]string{"go": "golang:1.26.10-bookworm", "javascript": "node:22-bookworm", "python": "python:3.13-bookworm"}[c.Language]
		}
		p.Samples = append(p.Samples, sample{c.ID, c.Pair, c.Suite, c.Split, c.Language, len(c.Expected), c.digest, image})
	}
	if len(p.Arms)*len(p.Samples)*p.Repeat > maxTrials {
		return p, fmt.Errorf("matrix exceeds %d trials", maxTrials)
	}
	p.Corpus = digest(p.Samples)
	return p, nil
}
