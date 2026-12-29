package harness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrPanelSession  = errors.New("independent Sleipnir session did not complete")
	ErrPanelEvidence = errors.New("invalid independent review evidence")
	ErrPanelWorkers  = errors.New("coordinator rejected the independent reviews")

	// Limit actual processes across concurrent panel requests in this service.
	panelSlots = make(chan struct{}, 8)
)

const (
	maxPanelPrompt = 4 << 20
	maxPanelOutput = 32 << 20
)

// Panel runs independent, non-delegating reviewers and then a separate
// coordinator. task receives zero-based indexes in order. The coordinator
// callback must validate and blind the worker claims before composing its
// prompt. It receives a copy of the panel-01...panel-NN answer map. The final
// result also contains "main". Treat every response as private untrusted data.
//
// Reviewers share the verified checkout and the service's renewable login.
// Each process gets a fresh private state directory. The caller owns the
// deadline, checkout revision checks and domain-specific answer validation.
func Panel(ctx context.Context, cfg Config, binary, chatGPTFile, src, parent string, task func(int) string,
	coordinator func(map[string]string) (string, error)) (map[string]string, Stats, error) {
	failed := Stats{Error: true}
	if err := cfg.Validate(); err != nil {
		return nil, failed, err
	}
	if _, ok := ctx.Deadline(); !ok || task == nil || coordinator == nil {
		return nil, failed, errors.New("independent review requires a deadline and both prompts")
	}
	if err := ctx.Err(); err != nil {
		return nil, failed, err
	}

	// The extra coordinator gets the same ceiling as each worker. Sleipnir
	// treats zero as unlimited, so even a tiny per-session budget must fail.
	cfg.Budget = math.Floor(cfg.Budget/float64(cfg.Team+1)*1e6) / 1e6
	if cfg.Budget <= 0 || math.IsInf(cfg.Budget, 0) {
		return nil, failed, errors.New("independent review requires a positive per-session budget")
	}
	if err := CheckCheckout(src); err != nil {
		return nil, failed, err
	}
	if !outside(src, parent) || !outside(src, chatGPTFile) || !outside(filepath.Dir(chatGPTFile), parent) {
		return nil, failed, errors.New("independent session state and login must reside outside the checkout")
	}
	if err := CheckAuth(chatGPTFile); err != nil {
		return nil, failed, err
	}
	if !filepath.IsAbs(binary) && filepath.Base(binary) != binary {
		return nil, failed, panelSessionFailure("worker", "executable")
	}
	path, err := exec.LookPath(binary)
	if err != nil || !outside(src, path) {
		return nil, failed, panelSessionFailure("worker", "executable")
	}
	cli, err := Preflight(ctx, path)
	if err != nil {
		return nil, failed, err
	}

	goals := make([]string, cfg.Team)
	for i := range goals {
		if err := ctx.Err(); err != nil {
			return nil, failed, err
		}
		goals[i] = task(i)
		if !validPanelGoal(goals[i]) {
			return nil, failed, errors.New("invalid independent review prompt")
		}
	}
	runner := panelRunner{binary: cli.Binary, auth: chatGPTFile, src: src, parent: parent,
		args: panelArgs(cfg), config: cfg, index: cfg.Team}
	workers := make([]panelReply, cfg.Team)
	workerCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			worker := runner
			worker.index = i
			workers[i] = worker.run(workerCtx, "worker", goals[i])
			if workers[i].err != nil {
				stop(fmt.Errorf("reviewer %02d: %w", i+1, workers[i].err))
			}
		})
	}
	wg.Wait()
	clear(goals)

	total := Stats{Plan: true}
	fail := func(err error) (map[string]string, Stats, error) {
		total.Error = true
		return nil, total, err
	}
	answers := make(map[string]string, cfg.Team+1)
	seen := make(map[[sha256.Size]byte]bool, cfg.Team+1)
	// Each session's measured usage counts, including failed runs. A repeated
	// session identifier cannot earn another vote or a successful worker slot.
	for i, w := range workers {
		total.Plan = total.Plan && w.stats.Plan
		if err := total.add(w.stats); err != nil {
			return fail(ErrPanelEvidence)
		}
		if w.err != nil || seen[w.session] {
			continue
		}
		seen[w.session] = true
		answers[fmt.Sprintf("panel-%02d", i+1)] = w.text
		total.Workers++
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if err := context.Cause(workerCtx); err != nil {
		return fail(err)
	}
	if total.Workers != cfg.Team {
		return fail(ErrPanelEvidence)
	}

	goal, err := coordinator(maps.Clone(answers))
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if err != nil || !validPanelGoal(goal) {
		return fail(panelRejection(err, goal, cfg.Team))
	}
	main := runner.run(ctx, "coordinator", goal)
	total.Plan = total.Plan && main.stats.Plan
	if err := total.add(main.stats); err != nil {
		return fail(ErrPanelEvidence)
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if main.err != nil {
		return fail(fmt.Errorf("coordinator: %w", main.err))
	}
	if seen[main.session] || total.Check(cfg.Team) != nil {
		return fail(ErrPanelEvidence)
	}
	answers["main"] = main.text
	return answers, total, nil
}

func validPanelGoal(s string) bool {
	return len(s) <= maxPanelPrompt && strings.TrimSpace(s) != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// Retain the standard pinned model, sandbox and read-only policy. Remove all
// child-agent settings and disable both delegation and automatic surveys.
func panelArgs(cfg Config) []string {
	base := cfg.runArgs("-", Model, Effort)
	args := []string{"run", "--json", "--no-agents", "--no-recon"}
	for i := 1; i < len(base); i++ {
		switch base[i] {
		case "--agent-model", "--agents-max", "--agents-depth", "--review":
			i++ // flag and its argument
		case "--json", "--no-agents", "--no-recon":
		default:
			args = append(args, base[i])
		}
	}
	return args
}

type panelRunner struct {
	binary, auth, src, parent string
	args                      []string
	config                    Config
	index                     int
}

type panelReply struct {
	stats   Stats
	session [sha256.Size]byte
	text    string
	err     error
}

func (r panelRunner) run(ctx context.Context, role PanelRole, goal string) (reply panelReply) {
	select {
	case panelSlots <- struct{}{}:
		defer func() { <-panelSlots }()
	case <-ctx.Done():
		reply.err = ctx.Err()
		return
	}
	if err := ctx.Err(); err != nil {
		reply.err = err
		return
	}
	if err := CheckCheckout(r.src); err != nil {
		reply.err = panelSessionFailure(role, "checkout")
		return
	}
	home, err := NewHome(r.parent, r.auth)
	if err != nil {
		reply.err = panelSessionFailure(role, "home")
		return
	}
	defer os.RemoveAll(home)

	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	evidence := new(panelEvidence)
	output := &panelOutput{Stream: Stream{Abort: cancel, panel: evidence,
		Progress: r.config.Progress, activity: Activity{Group: r.index}}}
	cmd := r.config.Command(processCtx, r.binary, r.args)
	cmd.Dir, cmd.Env = r.src, Env(home)
	cmd.Stdin, cmd.Stdout = strings.NewReader(goal), output
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()
	reply.stats, err = output.summarize()
	// A failed run may have no terminal record, or one rejected before its
	// aggregate usage was decoded. Preserve measured response tokens in
	// either case. Never add both totals, or repair a successful result.
	if !output.result || (err != nil && reply.stats.InputTokens == 0 && reply.stats.OutputTokens == 0) {
		reply.stats.InputTokens = evidence.observed.InputTokens
		reply.stats.CacheReads = evidence.observed.CacheReads
		reply.stats.OutputTokens = evidence.observed.OutputTokens
	}
	switch {
	case errors.Is(err, ErrPanelEvidence), errors.Is(err, errDrift):
		reply.err = ErrPanelEvidence
	case err != nil, runErr != nil:
		// The first failed reviewer owns the cancellation cause. A peer
		// stopped by that cause did not suffer a separate session failure.
		reply.err = ctx.Err()
		if reply.err == nil {
			reply.err = panelSessionFailure(role, output.failureReason(err, cmd.ProcessState))
		}
	case !reply.stats.Plan, reply.stats.CostUSD != 0, reply.stats.Workers != 0, reply.stats.Steps < 1,
		reply.stats.InputTokens < 1, reply.stats.OutputTokens < 1, !evidence.final, !evidence.identified:
		reply.err = ErrPanelEvidence
	default:
		reply.text = panelObject(output.Answers()["main"])
		if reply.text == "" {
			reply.err = ErrPanelEvidence
		} else {
			reply.session = evidence.session
			output.completeActivity(role == "worker")
		}
	}
	return
}

// The general event stream bounds each record and each final answer. Bound
// total stdout too, while draining the pipe after cancellation.
type panelOutput struct {
	Stream
	n int
}

func (p *panelOutput) Write(b []byte) (int, error) {
	if len(b) > maxPanelOutput-p.n {
		p.reject(ErrPanelEvidence)
		return len(b), nil
	}
	p.n += len(b)
	return p.Stream.Write(b)
}

type panelEvidence struct {
	session           [sha256.Size]byte
	final, identified bool
	observed          Stats
	terminal          PanelReason
}

// observe runs only for panel streams. Check agent identity even on events
// that the generic stream deliberately ignores. Never retain raw session IDs.
func (p *panelEvidence) observe(kind string, line []byte) bool {
	var h struct {
		Agent  string `json:"agent"`
		Name   string `json:"name"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
		Stop   string `json:"stop"`
		Usage  usage  `json:"usage"`
	}
	if !utf8.Valid(line) || json.Unmarshal(line, &h) != nil || h.Agent != "" && h.Agent != "main" {
		return false
	}
	// Unknown metadata, tool and thinking events aren't otherwise decoded.
	if (h.Model != "" && h.Model != Model && h.Model != strings.TrimPrefix(Model, "chatgpt/")) ||
		(h.Effort != "" && h.Effort != Effort) {
		return false
	}
	switch kind {
	case "response":
		if h.Agent != "main" || p.final || !h.Usage.valid() {
			return false
		}
		u := h.Usage
		measured := Stats{InputTokens: u.inputTokens(), CacheReads: u.CacheReads, OutputTokens: u.Output}
		if p.observed.add(measured) != nil {
			return false
		}
		p.final = u.Output > 0 && (h.Stop == "" || h.Stop == "end_turn")
	case "text", "thinking", "reset", "tool_start", "tool_end":
		return !p.final && h.Agent == "main" && h.Name != "agent"
	case "result":
		var terminal struct {
			Session    string           `json:"session"`
			Text       string           `json:"text"`
			Error      panelStatusField `json:"error"`
			Unfinished panelStatusField `json:"unfinished"`
		}
		if json.Unmarshal(line, &terminal) != nil {
			return false
		}
		// Record only the category. Stream still owns result validation.
		switch {
		case terminal.Error == panelAbsent:
			p.terminal = "invalid_result"
		case terminal.Error == panelNonempty:
			p.terminal = "reported_error"
		case terminal.Unfinished == panelNonempty:
			p.terminal = "unfinished"
		case h.Usage.Output == 0:
			p.terminal = "empty_usage"
		case h.Stop != "" && h.Stop != "end_turn":
			p.terminal = "unexpected_stop"
		}
		id := terminal.Session
		if len(id) > 0 && len(id) <= 256 && strings.TrimSpace(id) == id && strings.TrimSpace(terminal.Text) != "" {
			p.session = sha256.Sum256([]byte(id))
			p.identified = true
		}
	}
	return true
}

// Validate only the envelope here. The caller owns the domain schema.
func panelObject(raw string) string {
	if len(raw) > answerSize {
		return ""
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		head, body, ok := strings.Cut(raw, "\n")
		if !ok || (strings.TrimSpace(head) != "```" && !strings.EqualFold(strings.TrimSpace(head), "```json")) || !strings.HasSuffix(body, "```") {
			return ""
		}
		raw = strings.TrimSpace(strings.TrimSuffix(body, "```"))
	}
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &object) != nil || len(object) == 0 {
		return ""
	}
	return raw
}
