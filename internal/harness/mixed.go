package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// A roster contains catalogue IDs only. URLs, routing suffixes, aliases,
// credentials and model-to-role syntax are outside this configuration.
var modelID = regexp.MustCompile(`^heimdallm/[a-z0-9]+([._-][a-z0-9]+)*/[a-z0-9]+([._-][a-z0-9]+)*$`)

// ValidateModels accepts an empty roster for the default Astra profile.
func ValidateModels(models []string) error {
	if len(models) > 8 {
		return errors.New("at most eight Heimdallm models can share a review")
	}
	seen := map[string]bool{}
	for _, model := range models {
		if len(model) > 200 || !modelID.MatchString(model) {
			return errors.New("expected a Heimdallm catalogue ID of the form heimdallm/author/model")
		}
		if seen[model] {
			return errors.New("duplicate Heimdallm model")
		}
		seen[model] = true
	}
	return nil
}

// CheckHeimdallmKey validates an operator-supplied private file without reading
// its contents. It does not test the credential against the provider.
func CheckHeimdallmKey(path string) error {
	f, err := openKey(path)
	if err != nil {
		return err
	}
	return f.Close()
}

const maxKey = 4096

var errKey = errors.New("Heimdallm requires a private service-owned key file (0400 or 0600)")

func openKey(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errKey
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errKey
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && (info.Mode().Perm() == 0o400 || info.Mode().Perm() == 0o600) &&
		info.Size() > 0 && info.Size() <= maxKey {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1 {
			return f, nil
		}
	}
	_ = f.Close()
	return nil, errKey
}

// ValidHeimdallmKey applies the same bounded file format to managed writes
// and worker reads. The size limit includes any trailing line endings.
func ValidHeimdallmKey(raw []byte) bool {
	if len(raw) > maxKey {
		return false
	}
	key := bytes.TrimRight(raw, "\r\n")
	return len(key) > 0 && bytes.IndexFunc(key, func(r rune) bool {
		return r < 0x21 || r > 0x7e
	}) < 0
}

// readKey opens the same descriptor it checks. No key file is copied into the
// work area. Sleipnir receives the key only through its process environment.
func readKey(path string) ([]byte, error) {
	f, err := openKey(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxKey+1))
	if err != nil || !ValidHeimdallmKey(raw) {
		clear(raw)
		return nil, errKey
	}
	return bytes.TrimRight(raw, "\r\n"), nil
}

// CheckMixed applies the aggregate review gate to a paid roster. Each group
// must also pass its own gate before its answers can enter the combined map.
func (s Stats) CheckMixed(team int) error {
	if s.Plan || s.CostUSD < 0 || math.IsNaN(s.CostUSD) || math.IsInf(s.CostUSD, 0) {
		return errors.New("unexpected billing route for Heimdallm review")
	}
	return s.checkWorkers(team, 8, true)
}

var perspectives = [...]string{
	"Compare current behavior with the documented product contract and changed requirements.",
	"Check how callers consume the result and whether existing consumers keep working.",
	"Consider boundary values, defaults and empty inputs under the stated policy.",
	"Check state transitions and whether repeated operations preserve documented invariants.",
	"Review ordinary error handling and recovery against the requirements.",
	"Trace data ownership and project boundaries as described in the product contract.",
	"Compare the expected behavior with examples and regression test expectations.",
	"Look for counterexamples that disprove apparent regressions and distinguish intended changes.",
}

// GroupBreakdown is ordered by the configured roster. Usage never includes
// nested groups, participant identifiers or answer text.
type GroupBreakdown struct {
	Items []GroupUsage
}

type GroupUsage struct {
	Focus string
	Usage Stats
}

// GroupSize assigns the remainder to the first entries in roster order.
func GroupSize(team, models, i int) int {
	if models < 1 || i < 0 || i >= models || team < 1 {
		return 0
	}
	n := team / models
	if i < team%models {
		n++
	}
	return n
}

type group struct {
	batch   *batchEvidence
	index   int
	config  Config
	model   string
	goal    string
	answers map[string]string
	stats   Stats
}

type groupFailure struct {
	number int
	reason string
	cause  error
}

func (e *groupFailure) Error() string {
	return fmt.Sprintf("Heimdallm group %d failed. %s", e.number, e.reason)
}
func (e *groupFailure) Unwrap() error { return e.cause }

// GroupFailure returns a fixed operator-facing diagnosis for the first
// failing process. Never interpolate subprocess errors, prompts or paths.
func GroupFailure(err error) string {
	var failure *groupFailure
	if errors.As(err, &failure) {
		return failure.Error()
	}
	return "A Heimdallm reviewer group failed. Check the models, sandbox and provider budget."
}

func (g *group) failure(err error) error {
	reason := "Sleipnir did not return a complete result."
	switch {
	case errors.Is(err, errBatchFormat):
		reason = "A worker record had missing or unexpected fields."
	case errors.Is(err, errBatchOrder):
		reason = "A worker sent duplicate or out-of-order completion records."
	case errors.Is(err, errBatchIdentity):
		reason = "The worker identity or task index did not match the roster."
	case errors.Is(err, errBatchProtocol):
		reason = "The restricted launcher emitted an unsupported record type."
	case errors.Is(err, errBatchLedger):
		reason = "The final assignment list did not match the dispatched workers."
	case errors.Is(err, errBatchExit):
		reason = "The worker process ended without a final usage report. Further automatic retries stopped."
	case errors.Is(err, errBatchStop):
		reason = "A worker reported a refusal or an unsupported response type."
	case errors.Is(err, errBatchUsage):
		reason = "The provider returned invalid token counts."
	case errors.Is(err, errNoBatchReplies):
		reason = "No worker produced a complete answer. The provider returned failed, empty or truncated responses."
	case errors.Is(err, errDrift):
		reason = "The reported model did not match the roster."
	case errors.Is(err, errStream):
		reason = "Sleipnir reported an error or returned an invalid event stream."
	case g.stats.Plan:
		reason = "The provider reported an unexpected billing route."
	case g.stats.CostUSD > g.config.Budget:
		reason = "The group exceeded its allocated provider budget."
	case g.stats.Workers < g.config.Team && g.stats.InputTokens > 0:
		reason = fmt.Sprintf("%d of %d required workers returned a finished response.", g.stats.Workers, g.config.Team)
	case g.stats.Workers >= g.config.Team:
		reason = "The group did not produce a usable set of answers."
	}
	return &groupFailure{number: g.index + 1, reason: reason, cause: err}
}

// BatchFailure exposes only fixed diagnoses. Batch uses one process per model,
// so the caller supplies the model index from the enclosing roster.
func BatchFailure(err error) string {
	var failure *groupFailure
	if errors.As(err, &failure) {
		return failure.reason
	}
	if errors.Is(err, errBatchInput) {
		return "The packaged assignments exceeded the input limits or were invalid."
	}
	return "The worker batch could not be validated."
}

// Mixed runs one Sleipnir process per Heimdallm model with a separate
// coordinator and direct children. It returns m1/main, m1/<worker>, m2/main,
// etc. in configured model order. No group can substitute for another.
// The caller supplies the deadline and validates the contents of each answer.
func Mixed(ctx context.Context, cfg Config, binary, keyFile, src, parent string, models []string,
	prompt func(workerCount int, perspective string) string) (map[string]string, Stats, error) {
	failed := Stats{Error: true}
	if err := cfg.ValidateMixed(); err != nil {
		return nil, failed, err
	}
	if err := ValidateModels(models); err != nil {
		return nil, failed, err
	}
	if len(models) == 0 || prompt == nil {
		return nil, failed, errors.New("a mixed review requires a nonempty roster and a prompt")
	}
	if _, ok := ctx.Deadline(); !ok {
		return nil, failed, errors.New("a mixed review requires a deadline")
	}
	// Round down so the sum of per-process limits cannot exceed the requested
	// decimal amount. Zero means unlimited to Sleipnir, so reject it.
	share := math.Floor((cfg.Budget/float64(len(models)))*1e6) / 1e6
	if share <= 0 || math.IsInf(share, 0) {
		return nil, failed, errors.New("a mixed review requires a positive budget per model")
	}
	path, key, err := prepareMixed(ctx, binary, keyFile, src, parent)
	if err != nil {
		return nil, failed, err
	}
	defer clear(key)
	groups := make([]group, len(models))
	for i, model := range models {
		c := cfg
		c.Team = GroupSize(cfg.Team, len(models), i)
		c.Budget = share
		goal := prompt(c.Team, perspectives[i])
		if len(goal) > 8<<20 || strings.TrimSpace(goal) == "" || !utf8.ValidString(goal) || strings.ContainsRune(goal, 0) {
			return nil, failed, errors.New("invalid mixed review prompt")
		}
		groups[i] = group{index: i, config: c, model: model, goal: goal}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	for i := range groups {
		wg.Go(func() {
			if err := groups[i].run(ctx, path, key, src, parent); err != nil {
				cancel(groups[i].failure(err))
			}
		})
	}
	wg.Wait()
	all := map[string]string{}
	total := Stats{Groups: &GroupBreakdown{Items: make([]GroupUsage, len(groups))}}
	for i, g := range groups {
		total.Groups.Items[i] = GroupUsage{Focus: perspectives[i], Usage: g.stats}
		if err := total.add(g.stats); err != nil {
			return nil, failed, err
		}
		for id, answer := range g.answers {
			all[fmt.Sprintf("m%d/%s", i+1, id)] = answer
		}
	}
	if err := context.Cause(ctx); err != nil {
		total.Error = true
		return nil, total, err
	}
	if err := total.CheckMixed(cfg.Team); err != nil {
		total.Error = true
		return nil, total, err
	}
	return all, total, nil
}

// prepareMixed validates the checkout and pinned CLI before reading the
// dedicated provider key. The caller must clear the returned bytes.
func prepareMixed(ctx context.Context, binary, keyFile, src, parent string) (string, []byte, error) {
	if err := CheckCheckout(src); err != nil {
		return "", nil, err
	}
	if !outside(src, parent) || !outside(src, keyFile) || !filepath.IsAbs(keyFile) {
		return "", nil, errors.New("review state and provider credentials must reside outside the checkout")
	}
	if !filepath.IsAbs(binary) && filepath.Base(binary) != binary {
		return "", nil, errors.New("mixed review requires a trusted Sleipnir executable")
	}
	path, err := exec.LookPath(binary)
	if err != nil || !outside(src, path) {
		return "", nil, errors.New("mixed review requires a trusted Sleipnir executable")
	}
	cli, err := Preflight(ctx, path)
	if err != nil {
		return "", nil, err
	}
	key, err := readKey(keyFile)
	if err != nil {
		return "", nil, err
	}
	return cli.Binary, key, nil
}

func outside(root, candidate string) bool {
	if root == "" || candidate == "" {
		return false
	}
	canonical := func(path string) (string, error) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(abs)
	}
	r, err := canonical(root)
	if err != nil {
		return false
	}
	c, err := canonical(candidate)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(r, c)
	return err == nil && !filepath.IsLocal(rel)
}

func (g *group) run(ctx context.Context, binary string, key []byte, src, parent string) error {
	home, err := privateHome(parent)
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := &Stream{mixedModel: g.model, mixedWorkers: g.config.Team, batch: g.batch,
		Abort: cancel, Progress: g.config.Progress, activity: Activity{Group: g.index}}
	cmd := g.config.Command(ctx, binary, g.config.runArgs("-", g.model, ""))
	cmd.Dir = src
	cmd.Env = append(Env(home), "HEIMDALLM_API_KEY="+string(key))
	cmd.Stdin, cmd.Stdout = strings.NewReader(g.goal), stream
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	runErr := cmd.Run()
	cmd.Env = nil
	return g.accept(stream, key, runErr)
}

// ErrBatchCutoff identifies a native group with exactly one truncated
// response per slot, no usable answers and a verified terminal ledger.
var ErrBatchCutoff = fmt.Errorf("all responses reached the output limit: %w", errNoBatchReplies)

func (g *group) accept(stream *Stream, key []byte, runErr error) error {
	var err error
	g.stats, err = stream.summarize()
	if err != nil {
		return err
	}
	if runErr != nil {
		return errors.New("Sleipnir did not complete")
	}
	expected := g.config.Team
	if g.batch != nil {
		expected -= g.batch.missing
		if expected < 1 {
			if n := g.config.Team; n > 0 && g.batch.native && g.batch.missing == n && len(g.batch.turns) == n &&
				g.stats.ProviderTurns == n && g.stats.Cutoffs == n && g.stats.Workers == 0 &&
				!g.stats.Plan && !g.stats.Error && g.stats.CostUSD >= 0 && g.stats.CostUSD <= g.config.Budget {
				return ErrBatchCutoff
			}
			return errNoBatchReplies
		}
	}
	// A native queue may contain more assignments than concurrent slots.
	// The exact answer and worker counts are checked against the roster below.
	required := expected
	if g.batch != nil && g.batch.native {
		required = min(required, MaxTeam(true))
	}
	if err := g.stats.checkWorkers(required, 1, true); err != nil {
		return err
	}
	if g.stats.Plan || g.stats.CostUSD > g.config.Budget {
		return errors.New("unexpected billing route or provider budget exceeded")
	}
	answers := stream.Answers()
	if g.batch != nil {
		if len(answers) != expected || g.stats.Workers != expected {
			return errStream
		}
	} else if len(answers) < g.config.Team+1 || strings.TrimSpace(answers["main"]) == "" {
		return errors.New("incomplete group answer set")
	}
	for _, text := range answers {
		if strings.TrimSpace(text) == "" || strings.Contains(text, string(key)) {
			return errors.New("discarded unsafe review content")
		}
	}
	g.answers = answers
	if expected == g.config.Team {
		stream.completeActivity(false)
	}
	return nil
}

func (s *Stats) add(other Stats) error {
	if other.Workers > math.MaxInt-s.Workers || other.Steps > math.MaxInt-s.Steps ||
		other.InputTokens > math.MaxInt-s.InputTokens || other.OutputTokens > math.MaxInt-s.OutputTokens ||
		other.ReasoningTokens > math.MaxInt-s.ReasoningTokens || other.ProviderTurns > math.MaxInt-s.ProviderTurns ||
		other.Cutoffs > math.MaxInt-s.Cutoffs || other.CacheReads > math.MaxInt-s.CacheReads || math.IsInf(s.CostUSD+other.CostUSD, 0) ||
		math.IsInf(s.ListUSD+other.ListUSD, 0) {
		return errors.New("invalid aggregate usage")
	}
	s.Workers += other.Workers
	s.Steps += other.Steps
	s.InputTokens += other.InputTokens
	s.CacheReads += other.CacheReads
	s.OutputTokens += other.OutputTokens
	s.ReasoningTokens += other.ReasoningTokens
	s.ProviderTurns += other.ProviderTurns
	s.Cutoffs += other.Cutoffs
	s.CostUSD += other.CostUSD
	s.ListUSD += other.ListUSD
	s.Error = s.Error || other.Error
	return nil
}
