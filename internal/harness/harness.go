// Package harness defines Argus's shared Sleipnir invocation and evidence
// contract. It never starts a model. Callers own timeouts, workspace isolation
// and process lifetimes.
package harness

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	Model  = "chatgpt/gpt-6.3-astra"
	Effort = "medium"

	// An explicit image disables Sleipnir's auto-detection and its networked
	// dependency prefetch. Operators can supply a local image pinned by digest.
	DefaultImage = "golang:1.26.10-bookworm"
)

// Config only exposes the dimensions reviews can vary. A model, role override,
// delegated model or network option cannot come from the PR or trial config.
type Config struct {
	FileOnly bool
	// EvidenceOnly is trusted job policy. Independent panel sessions on an
	// ordinary checkout also skip recon, but keep the ordinary tools.
	EvidenceOnly bool
	Team         int
	Slots        int `json:"-"` // Concurrent children for a larger queue of restricted assignments.
	Depth        string
	Image        string
	Budget       float64
	// Progress runs inline on each process's output reader. A receiver must
	// return promptly and be safe to call concurrently from different groups.
	Progress func(Activity) `json:"-"`
}

// Deliberately narrow subset of Docker image references. Require a tag
// or content digest, even for images that have been preloaded.
var imageRef = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*(:[0-9]{1,5})?/)?([a-z0-9][a-z0-9._-]*/)*[a-z0-9][a-z0-9._-]*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}(@sha256:[a-f0-9]{64})?|@sha256:[a-f0-9]{64})$`)

// MaxTeam bounds the total delegated workers across all roster entries.
// The subscription and independent panel profiles keep their own limit.
func MaxTeam(mixed bool) int {
	if mixed {
		return 256
	}
	return 32
}

func (c Config) Validate() error { return c.validate(false, 8) }

// ValidateMixed checks the paid profile before it can start any sessions.
func (c Config) ValidateMixed() error { return c.validate(true, 8) }

func (c Config) validate(mixed bool, minimum int) error {
	if limit := MaxTeam(mixed); c.Team < minimum || c.Team > limit {
		return errors.New("harness requires " + strconv.Itoa(minimum) + " to " + strconv.Itoa(limit) + " review workers")
	}
	switch c.Depth {
	case "survey", "standard", "deep":
	default:
		return errors.New("harness depth must be survey, standard or deep")
	}
	if c.EvidenceOnly && !c.FileOnly {
		return errors.New("evidence-only reviews require the file-only launcher")
	}
	if c.FileOnly && c.Image != "" {
		return errors.New("file-only workers do not use a sandbox image")
	}
	if c.Image != "" && (len(c.Image) > 255 || !imageRef.MatchString(c.Image)) {
		return errors.New("harness requires a Docker image with a tag or digest")
	}
	if c.Budget < 0 || math.IsNaN(c.Budget) || math.IsInf(c.Budget, 0) {
		return errors.New("harness budget must be a finite nonnegative amount")
	}
	return nil
}

// RunArgs returns argv for exec.CommandContext. Pass "-" and send the goal on
// stdin to keep private review context out of process listings.
func (c Config) RunArgs(goal string) ([]string, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(goal) == "" || strings.ContainsRune(goal, 0) || !utf8.ValidString(goal) {
		return nil, errors.New("invalid review goal")
	}
	return c.runArgs(goal, Model, Effort), nil
}

// runArgs is called only once the public Config and any roster have passed
// validation. A mixed review splits Team and Budget between separate sessions.
func (c Config) runArgs(goal, model, effort string) []string {
	image := c.Image
	if image == "" {
		image = DefaultImage
	}
	// --agent-model replaces the child policy. The dedicated home does not
	// enable any fallback or role overrides. Keep all coordinator and worker
	// requests on this single route even when other credentials exist.
	args := []string{
		"run", "--json", "--model", model, "--agent-model", model + "=review",
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	args = append(args,
		"--agents-max", strconv.Itoa(c.slotCount()), "--agents-depth", "1",
		"--review", "any", "--git", "local", "--sandbox", "docker="+image,
		"--no-mcp", "--no-web", "--no-memory", "--mode", "plan",
	)
	if c.EvidenceOnly {
		args = append(args, "--no-recon")
	}
	if c.Budget > 0 {
		args = append(args, "--budget-usd", strconv.FormatFloat(c.Budget, 'g', -1, 64))
	}
	// Sleipnir accepts interspersed flags. End flag parsing explicitly.
	return append(args, "--", goal)
}

func (c Config) slotCount() int {
	if c.Slots > 0 && c.EvidenceOnly && c.FileOnly {
		return min(c.Team, c.Slots)
	}
	return c.Team
}
