package bench

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// This matrix uses the pre-panel protocol and a fixed synthetic case.
// Adding a new arm must leave historical plan IDs byte-for-byte stable.
func TestPrePanelPlanIdentity(t *testing.T) {
	o := Defaults()
	o.Configs = "A,B,C,D"
	o.Repeat = 2
	p, err := o.matrix([]fixture{{ID: "case-1", Pair: "postcard", Suite: "policy", Split: "dev", Language: "python", digest: strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	p.Assessment = "argus-readonly/v2"
	p.Protocol = "argus-bench/v1"
	p.Version = "v1.22.2"
	const prior = "0305d254c914456e969dda1f12b1043ec77536a54d981fad0895223dea993167"
	if got := digest(p); got != prior {
		t.Fatalf("historical matrix ID changed to %q", got)
	}

	a := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, task := range p.tasks() {
		a.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	if err := a.validateCounters(); err != nil {
		t.Fatal(err)
	}
	summary := a.summarize(time.Now())
	if summary.PlanID != prior || len(summary.Comparisons) != 6 {
		t.Fatal("historical report shape changed")
	}
	requireRoundTrip(t, summary)
}

func TestPanelRequiresExplicitSelection(t *testing.T) {
	o := testOptions(t)
	if Defaults().Configs != "A,B,C" {
		t.Fatal("default treatment changed")
	}
	o.Configs = "A,B,C,D,E"
	p, _, err := o.prepareMatrix()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Arms) != 5 || p.Arms[4].ID != "E" || p.Arms[4].Depth != "standard" || !p.Arms[4].Impact || p.Arms[4].Team != 8 {
		t.Fatal("panel must be matched to D")
	}
	if p.Model != "chatgpt/gpt-6.3-astra" || p.Effort != "medium" {
		t.Fatal("reviewer drift")
	}
	tasks := p.tasks()
	for _, task := range tasks {
		cfg := task.reviewConfig(o)
		if cfg.Panel != (task.arm.ID == "E") || len(cfg.Models) != 0 || cfg.Team != 8 {
			t.Fatal("unexpected panel selection or route")
		}
	}
	d, e := tasks[3].reviewConfig(o), tasks[4].reviewConfig(o)
	e.Panel = false
	if !reflect.DeepEqual(d, e) {
		t.Fatal("D and E differ beyond the independent panel")
	}
	tiny := o
	tiny.BudgetUSD = 1e-6
	if _, err := PlanID(tiny); err == nil {
		t.Fatal("zero budget per independent session accepted")
	}
	tiny.Configs = "D"
	if _, err := PlanID(tiny); err != nil {
		t.Fatal("panel budget check applied to historical route")
	}
	for _, bad := range []string{"E,E", "e", "D,E,E", "I", "F,F", "G,H,G", "h"} {
		o.Configs = bad
		if _, err := PlanID(o); err == nil {
			t.Fatalf("invalid request %q accepted", bad)
		}
	}
}

func checkMarkdownTables(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "%!") || !strings.Contains(text, panelNote) {
		t.Fatal("missing panel explanation or invalid format")
	}
	width, row := 0, 0
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "|") {
			if row != 0 && row < 3 {
				t.Fatal("incomplete table")
			}
			width, row = 0, 0
			continue
		}
		columns := strings.Split(strings.Trim(line, "|"), "|")
		if width == 0 {
			width = len(columns)
		}
		if !strings.HasSuffix(line, "|") || len(columns) != width {
			t.Fatalf("table row has %d columns, expected %d: %s", len(columns), width, line)
		}
		if row == 1 {
			for _, col := range columns {
				if strings.Trim(col, ":") != "---" {
					t.Fatal("missing GFM separator")
				}
			}
		}
		row++
	}
}

func TestFiveArmReportAndUncertainty(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A,B,C,D,E"
	o.Repeat = 2
	a := measured(t, o)
	root := testRoot(t, o.Out)
	s, err := a.writeReports(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Configs) != 5 || len(s.Comparisons) != 10 || s.Completed != 40 || s.Planned != 40 {
		t.Fatal("five treatment arms require ten comparisons")
	}
	requireRoundTrip(t, s)
	b, err := os.ReadFile(filepath.Join(o.Out, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	report := string(b)
	checkMarkdownTables(t, report)
	for _, c := range s.Comparisons {
		if c.Clusters != 2 || c.Pairs != 8 || c.Ties != 8 || strings.Count(report, "|"+c.Left+" − "+c.Right+"|") != 1 {
			t.Fatal("missing or repeated matched family comparison")
		}
	}
	if !strings.Contains(report, "|E|standard + impact map + independent panel|8/8|") ||
		!strings.Contains(report, "|E|Any false positive or miss|2/2|0/2|77.6%|") {
		t.Fatal("panel missing from evidence table")
	}
	before := measured(t, o)
	for _, task := range a.Plan.tasks() {
		if task.arm.ID == "E" {
			a.Trials[task.key()] = []attempt{{Failure: "workers", StartedAt: time.Now()}}
			break
		}
	}
	s, err = a.writeReports(root)
	if err != nil {
		t.Fatal(err)
	}
	requireRoundTrip(t, s)
	for _, c := range s.Comparisons {
		excluded := 0
		if c.Right == "E" || c.Left == "E" {
			excluded = 1
		}
		if c.Excluded != excluded || c.Pairs+excluded != 8 {
			t.Fatal("incomplete panel miscounted")
		}
	}
	h := compareHistory(before, a)
	if h.Complete || !h.Compatible || len(h.Configs) != 5 || h.Configs[4].Paired.Pairs != 7 {
		t.Fatal("incorrect longitudinal panel matching")
	}
	checkMarkdownTables(t, h.Markdown())
	s.Configs[4].Impact = false
	if _, err := DecodeSummary(summaryBytes(t, s)); err == nil {
		t.Fatal("altered E configuration accepted")
	}
}

// Each synthetic process answers for itself. Only the role name is retained
// to assert that the coordinator ran after eight independent worker sessions.
const syntheticPanelProcess = `#!/bin/sh
set -eu
here=$(dirname "$0")
case "$*" in
    version | 'run --help') exec "$here/probe" "$@" ;;
    run\ *) ;;
    *) exit 8 ;;
esac
case "$*" in
    *--sandbox-network* | *--trust-project* | *--agents-max* | *--agent-model*) exit 9 ;;
esac
for needed in '--model chatgpt/gpt-6.3-astra' '--effort medium' '--no-agents' '--no-recon' '--sandbox docker=' '--mode plan' '--no-mcp' '--no-memory' '--no-web' '--git local' '--budget-usd 0.444444'; do
    case "$*" in
        *"$needed"*) ;;
        *) exit 10 ;;
    esac
done
test -f parts/display.py
test ! -e case.json
test ! -e .proofs
test -z "${GITHUB_TOKEN:-}"
test -z "${OPENAI_API_KEY:-}"
prompt=$(cat)
case "$prompt" in
    *salt-33*|*salt-52*|*"a reduced allocation leaves"*) exit 11 ;;
esac
case "$prompt" in
    *"Code map."*"Untrusted HEAD excerpts at "*"return tiles(pattern, remaining(limit, placed))"*) ;;
    *) exit 12 ;;
esac
case "$prompt" in
    "Independent review "*)
        case "$prompt" in *"Negative capacity can produce"*) exit 13 ;; esac
        echo worker >> "$here/roles" ;;
    "You are the final reviewer."*"Untrusted proposed observations:"*"Negative capacity can produce"*)
        echo coordinator >> "$here/roles" ;;
    *) exit 14 ;;
esac
id=$$
if [ -e "$here/no-result" ]; then exit 1; fi
if [ -e "$here/repeat-id" ]; then id=1234; fi
if [ -e "$here/wrong-source" ]; then
    sed "s/PROCESS_ID/$id/g;s#parts/display.py#unrelated.py#g" "$here/events"
else
    sed "s/PROCESS_ID/$id/g" "$here/events"
fi
`

func TestPanelSyntheticProcess(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "do-not-forward")
	t.Setenv("OPENAI_API_KEY", "do-not-forward")
	for _, tc := range []struct{ name, code string }{
		{"distinct", ""},
		{"repeat-id", "panel_evidence"},
		{"wrong-source", "panel_workers"},
		{"no-result", "panel_session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := isolatedOptions(t, 0, "E")
			dir := filepath.Dir(o.Binary)
			if tc.code != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			var output bytes.Buffer
			s, err := Run(t.Context(), o, &output)
			if len(s.Configs) != 1 {
				t.Fatalf("no panel report: %v %s", err, output.String())
			}
			m := s.Configs[0]
			if tc.code != "" {
				if err == nil || s.Completed != 0 || s.Failed != 2 || m.Failures[tc.code] != 2 || m.F1 != nil || m.ControlCases != 0 {
					t.Fatalf("failed panel was scored or misclassified: %v %s", err, output.String())
				}
				roles, err := os.ReadFile(filepath.Join(dir, "roles"))
				if err != nil || bytes.Contains(roles, []byte("coordinator")) {
					t.Fatal("incomplete panel was sent to coordinator")
				}
			} else {
				if err != nil || s.Completed != 2 || s.Failed != 0 || m.WorkerMin != 8 || m.TruePositives != 1 || m.FalsePositives != 1 ||
					m.InputTokens != 1800 || m.OutputTokens != 36 || m.ListUSD != 22.5 {
					t.Fatalf("unexpected panel result: %v %+v %s", err, m, output.String())
				}
				roles, err := os.ReadFile(filepath.Join(dir, "roles"))
				if err != nil || string(roles) != strings.Repeat(strings.Repeat("worker\n", 8)+"coordinator\n", 2) {
					t.Fatal("expected two independent panels, each with exactly eight reviewers then a coordinator")
				}
			}
			requireRoundTrip(t, s)
			for _, file := range []string{"results.json", "summary.json", "report.md"} {
				b, err := os.ReadFile(filepath.Join(o.Out, file))
				if err != nil {
					t.Fatal(err)
				}
				for _, forbidden := range []string{"do-not-forward", "Negative capacity", "parts/display.py", "return tiles(pattern", "panel-1234", "Untrusted HEAD excerpts"} {
					if bytes.Contains(b, []byte(forbidden)) {
						t.Fatal("unexpected raw evidence in", file)
					}
				}
			}
		})
	}
}
