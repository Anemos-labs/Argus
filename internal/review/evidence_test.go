package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
)

func (cfg Config) buildEvidence(ctx context.Context, src, base, head string, d changes.Diff, out *Outcome) (string, error) {
	return cfg.prepareEvidence(ctx, src, base, head, d, out, nil)
}

func evidenceHistory(t *testing.T) (pipelineHistory, changes.Diff, Outcome) {
	t.Helper()
	h := newPipelineHistory(t)
	if _, err := git(t.Context(), h.origin, "", "checkout", "-q", "--detach", h.head); err != nil {
		t.Fatal(err)
	}
	d, err := changes.Read(t.Context(), h.origin, h.fork, h.head)
	if err != nil {
		t.Fatal(err)
	}
	m, err := codemap.Analyze(t.Context(), codemap.Request{
		Dir: h.origin, CacheDir: t.TempDir(), Installation: 1, RepositoryID: 7, Repo: pipelineRepo,
		Base: h.main, Head: h.head, MergeBase: h.fork,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := Outcome{Base: h.main, Map: &m}
	out.Memory.Context = "synthetic remembered note"
	// The working tree differs deliberately from every commit.
	for _, name := range []string{"quota.py", "badge.py", "AGENTS.md", "README.md"} {
		pipelineWrite(t, filepath.Join(h.origin, name), "mutable text from "+name, 0600)
	}
	if err := os.Symlink("AGENTS.md", filepath.Join(h.origin, "link.py")); err != nil {
		t.Fatal(err)
	}
	return h, d, out
}

func evidenceConfig(work string) Config {
	return Config{FileOnly: true, Restricted: true, Work: work, Team: 8, Depth: "standard", Budget: 4, Timeout: 10 * time.Second}
}

func TestRestrictedWorkerGetsOnlyImmutableEvidence(t *testing.T) {
	h, d, outcome := evidenceHistory(t)
	work, parent := t.TempDir(), t.TempDir()
	privateLogin := filepath.Join(t.TempDir(), "chatgpt.json")
	if err := os.Chmod(filepath.Dir(privateLogin), 0700); err != nil {
		t.Fatal(err)
	}
	pipelineWrite(t, privateLogin, "offline fixture", 0600)
	seen := map[string]bool{}
	for _, mode := range []string{"delegated", "mixed", "panel"} {
		t.Run(mode, func(t *testing.T) {
			cfg := evidenceConfig(work)
			if mode == "mixed" {
				cfg.Models = []string{"heimdallm/example/a", "heimdallm/example/b"}
				cfg.Work = "" // use a fresh nested job when only parent is available
			}
			cfg.Panel = mode == "panel"
			cfg.RelatedPaths = []string{"label.py"}
			input, err := prepareWorker(t.Context(), cfg, h.origin, parent, h.fork, h.head, d, &outcome)
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(input.parent)
			root := work
			if cfg.Work == "" {
				root = parent
			}
			if filepath.Dir(input.parent) != root || !strings.HasPrefix(filepath.Base(input.parent), "job-") ||
				input.src != filepath.Join(input.parent, "src") || input.src == h.origin || seen[input.parent] {
				t.Fatal("job was shared or prepared in the wrong workspace")
			}
			seen[input.parent] = true
			for path, want := range map[string]string{input.parent: "src", input.src: ".git", filepath.Join(input.src, ".git"): ""} {
				info, err := os.Lstat(path)
				if err != nil || info.Mode() != os.ModeDir|0700 {
					t.Fatal("worker paths must be private directories")
				}
				files, err := os.ReadDir(path)
				if err != nil || (want == "" && len(files) != 0) || (want != "" && (len(files) != 1 || files[0].Name() != want)) {
					t.Fatal("unexpected file in the empty job")
				}
			}
			if err := harness.CheckCheckout(input.src); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				home, err := harness.NewHome(input.parent, privateLogin)
				if err != nil || filepath.Dir(home) != input.parent || !strings.HasPrefix(filepath.Base(home), "argus-home-") || seen[home] {
					t.Fatal("session did not get a private sibling home")
				}
				seen[home] = true
			}
			for _, want := range []string{h.fork, h.head, d.Context, "Code map.", "badge.py", "VISIBLE = available(2)", "Untrusted", `"kind":"mapped"`} {
				if !strings.Contains(input.evidence, want) {
					t.Errorf("missing immutable evidence %q", want)
				}
			}
			for _, absent := range []string{h.origin, parent, work, "mutable text", "AGENTS.md", "label.py", "link.py", outcome.Memory.Context, "Verify against the checkout", "STATUS = available(2)"} {
				if strings.Contains(input.evidence, absent) {
					t.Error("included unchecked material or private state")
				}
			}
			args, err := cfg.Harness().RunArgs("-")
			if err != nil || !slices.Contains(args, "--no-recon") {
				t.Fatal("automatic surveys enabled in restricted mode")
			}
			cmd := cfg.Harness().Command(t.Context(), "unused", args)
			if cmd.Path != harness.FileOnlyLauncher || slices.Contains(cmd.Args, "--sandbox") {
				t.Fatal("restricted invocation bypassed the pinned launcher")
			}
		})
	}
}

func TestRestrictedPromptContracts(t *testing.T) {
	h, d, out := evidenceHistory(t)
	out.Map.Partial, out.Map.Truncated = true, true // only optional hints are incomplete
	source, err := (Config{}).buildEvidence(t.Context(), h.origin, h.fork, h.head, d, &out)
	if err != nil {
		t.Fatal(err)
	}
	cfg := evidenceConfig(t.TempDir())
	check := func(goal string) {
		t.Helper()
		for _, want := range []string{source, d.Context, evidenceRule, `"checked"`} {
			if !strings.Contains(goal, want) {
				t.Fatal("required evidence or instructions missing")
			}
		}
		if strings.Contains(strings.ToLower(goal), "checkout") || len(goal) > maxEvidencePrompt {
			t.Fatal("prompt asks for an unavailable checkout or exceeds the limit")
		}
	}
	for _, depth := range []string{"survey", "standard", "deep"} {
		group := cfg
		group.Depth = depth
		for _, mixed := range []bool{false, true} {
			if mixed {
				group.Team = 1
				group.Models = []string{"heimdallm/example/a"}
			}
			text := delegatedPrompt(group, h.fork, h.head, source)
			check(text)
			if !strings.Contains(text, "Copy all supplied evidence into every child task") || !strings.Contains(text, fmt.Sprintf("exactly %d distinct", group.Team)) {
				t.Error("delegation instructions omitted the worker count or full evidence")
			}
		}
	}
	cfg.Panel = true
	votes := map[string]string{}
	for i := range cfg.Team {
		check(panelAssignment(cfg, source, i))
		votes[fmt.Sprintf("panel-%02d", i+1)] = testNominations(t)
	}
	synthesis, err := panelCoordinator(cfg, d, source, votes)
	if err != nil {
		t.Fatal(err)
	}
	check(synthesis)
	oversize := strings.Repeat("x", maxEvidencePrompt+1)
	if boundedGoal(cfg, oversize) != "" || panelAssignment(cfg, oversize, 0) != "" {
		t.Fatal("oversized task was silently shortened")
	}
	if text, err := panelCoordinator(cfg, d, oversize, votes); text != "" || !errors.Is(err, ErrEvidenceDiff) {
		t.Fatal("arbitrator accepted an oversized task")
	}
	ordinary := Config{Team: 8, Depth: "standard"}
	if !strings.Contains(prompt(ordinary, h.fork, h.head, d, "ordinary hint"), "ordinary hint") ||
		!strings.Contains(panelAssignment(Config{}, "source", 0), "Consult the checkout") || boundedGoal(ordinary, oversize) != oversize {
		t.Fatal("normal review changed")
	}
}

func TestRestrictedEvidenceRejectsPartialOrUnsafeInput(t *testing.T) {
	h, d, out := evidenceHistory(t)
	for name, mutate := range map[string]func(*changes.Diff){
		"unverified": func(d *changes.Diff) { d.Partial = true },
		"clipped":    func(d *changes.Diff) { d.Truncated = true },
		"no files":   func(d *changes.Diff) { d.Files = nil },
		"no text":    func(d *changes.Diff) { d.Context = " " },
		"overflow":   func(d *changes.Diff) { d.Context = strings.Repeat("a", maxEvidenceDiff+1) },
		"invalid":    func(d *changes.Diff) { d.Context = "\xff" },
		"binary":     func(d *changes.Diff) { d.Context = "\x00" },
		"sensitive":  func(d *changes.Diff) { d.Context = "+2|token=synthetic-value" },
	} {
		t.Run(name, func(t *testing.T) {
			copy := d
			mutate(&copy)
			if evidence, err := (Config{}).buildEvidence(t.Context(), h.origin, h.fork, h.head, copy, &out); evidence != "" || !errors.Is(err, ErrEvidenceDiff) {
				t.Fatal("incomplete or unsafe source accepted")
			}
		})
	}
	for _, head := range []string{h.fork, h.main} {
		bad := *out.Map
		bad.Head = head
		if _, err := (Config{}).buildEvidence(t.Context(), h.origin, h.fork, h.head, d, &Outcome{Map: &bad}); !errors.Is(err, ErrEvidenceData) {
			t.Fatal("map from another revision accepted")
		}
	}
	if _, err := (Config{}).buildEvidence(t.Context(), h.origin, h.fork, h.head, d, &Outcome{Map: out.Map, Base: h.fork}); !errors.Is(err, ErrEvidenceData) {
		t.Fatal("map from another target accepted")
	}
	if _, err := (Config{}).buildEvidence(t.Context(), t.TempDir(), h.fork, h.head, d, nil); !errors.Is(err, ErrEvidenceData) {
		t.Fatal("missing snapshot accepted")
	}
	if text, err := (Config{}).buildEvidence(t.Context(), h.origin, h.fork, h.head, d, nil); err != nil || !strings.Contains(text, d.Context) || strings.Contains(text, "badge.py") {
		t.Fatal("a missing optional map must leave the full change intact")
	}
}

func TestRestrictedJobCannotBeInsideTheCheckout(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "src")
	link := filepath.Join(work, "other")
	if os.Mkdir(src, 0700) != nil || os.Symlink(src, link) != nil {
		t.Fatal("could not create synthetic layout")
	}
	for _, candidate := range []string{src, link, "", filepath.Join(work, "missing")} {
		if job, err := evidenceWorkspace(src, candidate); job != "" || !errors.Is(err, ErrEvidenceJob) {
			t.Fatal("unusable or overlapping worker root accepted")
		}
	}
	if file := filepath.Join(src, "candidate"); os.WriteFile(file, []byte("fixture"), 0600) != nil {
		t.Fatal("cannot create local fixture")
	}
	if _, err := outsideCheckout(src, filepath.Join(link, "candidate")); !errors.Is(err, ErrEvidenceJob) {
		t.Fatal("accepted provider state from the real checkout")
	}
	input, err := prepareWorker(t.Context(), Config{}, src, work, "", "", changes.Diff{}, nil)
	if err != nil || input.src != src || input.parent != work || input.evidence != "" {
		t.Fatal("ordinary scheduler lost its checkout")
	}
}

func TestRestrictedAssessFailsBeforeModelAndCleansWorkspace(t *testing.T) {
	h, _, out := evidenceHistory(t)
	cfg := evidenceConfig(t.TempDir())
	cfg.Restricted = false // explicit entry point must still enforce isolation
	cfg.FileOnly = false
	report, _, err := AssessRestricted(t.Context(), cfg, h.origin, cfg.Work, h.fork, h.head, out.Map)
	if report != nil || !errors.Is(err, ErrEvidenceMode) {
		t.Fatal("accepted a normal sandbox")
	}
	cfg.FileOnly = true
	if report, _, err := AssessRestricted(t.Context(), cfg, h.origin, cfg.Work, h.fork, h.head, out.Map); report != nil || !errors.Is(err, ErrEvidenceData) {
		t.Fatal("accepted a synthetic map from a different target tip")
	}
	for _, mode := range []string{"delegated", "mixed", "panel"} {
		current := cfg
		current.Panel = mode == "panel"
		if mode == "mixed" {
			current.Models = []string{"heimdallm/example/a"}
		}
		// No auth files exist. All three harnesses reject the missing
		// synthetic credentials before they can execute a model program.
		report, stats, err := AssessRestricted(t.Context(), current, h.origin, cfg.Work, h.fork, h.head, nil)
		if report != nil || err == nil || stats.Workers != 0 || errors.Is(err, ErrEvidenceJob) || errors.Is(err, ErrEvidenceDiff) || errors.Is(err, ErrEvidenceData) {
			t.Fatalf("unexpected %s result before launch: %v", mode, err)
		}
		if files, err := os.ReadDir(cfg.Work); err != nil || len(files) != 0 {
			t.Error("failed session left a worker job behind")
		}
	}
	if report, _, err := AssessRestricted(t.Context(), cfg, h.origin, cfg.Work, h.fork, h.main, nil); report != nil || err == nil || !strings.Contains(err.Error(), "checkout") {
		t.Fatal("ignored mismatch in the real checkout")
	}
	pipelineWrite(t, filepath.Join(h.origin, "quota.py"), strings.Repeat("z", 513)+"\n", 0600)
	for _, args := range [][]string{{"add", "--", "quota.py"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", "long line"}} {
		if _, err := git(t.Context(), h.origin, "", args...); err != nil {
			t.Fatal(err)
		}
	}
	head, err := git(t.Context(), h.origin, "", "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if report, _, err := AssessRestricted(t.Context(), cfg, h.origin, cfg.Work, h.head, head, nil); report != nil || !errors.Is(err, ErrEvidenceDiff) {
		t.Fatal("a clipped line did not prevent model launch")
	}
}

func TestRestrictedVariantsOnlyChangeSelectedInput(t *testing.T) {
	h, d, out := evidenceHistory(t)
	cfg := evidenceConfig(t.TempDir())
	cfg.Panel = true
	inputs := make(map[[2]bool]string)
	for _, balanced := range []bool{false, true} {
		for _, calibrated := range []bool{false, true} {
			run := cfg
			run.Balanced, run.Calibrated = balanced, calibrated
			pkg, err := run.buildEvidence(t.Context(), h.origin, h.fork, h.head, d, &out)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(pkg, "Code map sample, untrusted data.") != balanced || !strings.Contains(pkg, d.Context) ||
				strings.Contains(pkg, "mutable text") || strings.Contains(pkg, out.Memory.Context) || len(pkg) > maxEvidenceSource {
				t.Fatal("variant changed the evidence source or used the wrong map")
			}
			prompt := panelAssignment(run, pkg, 0)
			if strings.Contains(prompt, "Do not invent invariants.") != calibrated || !strings.Contains(prompt, evidenceRule) || !strings.Contains(prompt, pkg) {
				t.Fatal("variant changed review restrictions")
			}
			inputs[[2]bool{balanced, calibrated}] = pkg
		}
		if inputs[[2]bool{balanced, true}] != inputs[[2]bool{balanced, false}] {
			t.Fatal("instruction change affected evidence")
		}
	}
	ordinary := inputs[[2]bool{}]
	want := strings.Replace(ordinary, out.Map.Context(maxEvidenceMap), out.Map.BalancedPrompt(maxEvidenceMap), 1)
	if inputs[[2]bool{true, false}] != want || want == ordinary {
		t.Fatal("changed more than map formatting")
	}
}

func TestBatchMapIncludesOnlyIncidentEdges(t *testing.T) {
	m := codemap.Report{Links: []codemap.Link{
		{From: "caller", To: "assigned", Kind: "uses"}, {From: "assigned", To: "direct", Kind: "imports"},
		{From: "unrelated", To: "other", Kind: "imports"},
	}, ChangedPaths: []string{"unrelated"}}
	d := changes.Diff{Files: []changes.File{{Path: "assigned"}}}
	got := assignmentMap(m, d, maxEvidenceMap)
	if strings.Contains(got, "unrelated") || !strings.Contains(got, "caller") || !strings.Contains(got, "direct") || len(m.Links) != 3 || assignmentMap(m, changes.Diff{}, maxEvidenceMap) != "" {
		t.Fatal("assignment hints lost relevant edges, retained unrelated links or mutated the saved graph")
	}
}
