package review

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestGitHubThreadPlanPreview(t *testing.T) {
	out := savedReportExample()
	second := out.Findings[0]
	second.Path = out.Findings[1].Path
	second.Title = "a[b] uses = instead of += when x>y"
	unsafe := second
	unsafe.Title = "@someone"
	out.Findings = append(out.Findings, second, second, unsafe)
	plan, err := GitHubThreadPlan("o/r", 3, out)
	if err != nil || plan.Shown != 3 || len(plan.Threads) != 3 || plan.Withheld != 2 {
		t.Fatal("incorrect thread count", err)
	}
	for _, want := range []string{githubReportMarker + "\n", "Partial review", "13 of 16 changed paths verified", "3 shown · 2 withheld", "https://github.com/o/r/pull/3/files", "Reply", "Resolve conversation", "outdated", "<details>", "</details>", "2 files with findings", "🔴 Critical · **Wrong result**", "[`src/a file.go:5`](https://github.com/o/r/blob/" + out.Head + "/src/a%20file.go#L5) · Discuss L5"} {
		if !strings.Contains(plan.Body, want) {
			t.Errorf("missing %q in summary", want)
		}
	}
	if !strings.Contains(plan.ReviewBody, "Partial review") || !strings.Contains(plan.ReviewBody, "/commit/"+out.Head) {
		t.Fatal("missing review scope")
	}
	keyPattern := regexp.MustCompile(`^[0-9a-f]{64}$`)
	seen := map[string]bool{}
	for i, index := range []int{1, 2, 0} {
		d := plan.Threads[i]
		f := out.Findings[index]
		if d.Index != index || d.Path != f.Path || d.Line != f.Line || !keyPattern.MatchString(d.Key) || seen[d.Key] ||
			!strings.HasPrefix(d.Body, "<!-- argus:discussion:v1:"+d.Key+" -->\n") || !strings.Contains(d.Body, severity(f.Severity)) ||
			!strings.Contains(d.Body, Link("o/r", out.Head, Cite{File: f.Path, Line: f.Line})) || !strings.Contains(d.Body, fmt.Sprintf("%d independent confirmations", f.Confirms)) {
			t.Fatalf("incorrect discussion %d", i)
		}
		seen[d.Key] = true
	}
	if !strings.Contains(plan.Threads[1].Body, `a\[b\] uses = instead of += when x&gt;y`) {
		t.Fatal("unsafe title escaping")
	}
	raw, err := json.Marshal(plan)
	if err != nil || strings.Contains(string(raw), `"key":`) || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "someone") ||
		!strings.Contains(string(raw), `"reviewBody":`) || !strings.Contains(string(raw), `"index":0`) {
		t.Fatal("unexpected preview fields")
	}
	again, err := GitHubThreadPlan("o/r", 3, out)
	if err != nil || !reflect.DeepEqual(plan, again) {
		t.Fatal("non-deterministic preview")
	}
}

func TestGitHubThreadPlanKeyScope(t *testing.T) {
	out := savedReportExample()
	out.Findings = out.Findings[:1]
	key := func(repo string, number int) string {
		t.Helper()
		p, err := GitHubThreadPlan(repo, number, out)
		if err != nil || len(p.Threads) != 1 {
			t.Fatal("missing thread", err)
		}
		return p.Threads[0].Key
	}
	old := key("o/r", 3)
	out.Head = strings.Repeat("c", 40)
	out.Base = strings.Repeat("d", 40)
	out.Status = "completed"
	f := &out.Findings[0]
	f.Severity = "high"
	f.Confirms = 256
	if old != key("O/R", 3) {
		t.Fatal("push or changed vote replaced a discussion")
	}
	if old == key("o/other", 3) || old == key("o/r", 4) {
		t.Fatal("discussion crossed PR boundary")
	}
	original := *f
	for _, change := range []func(*Summary){func(s *Summary) { s.Path = "other.go" }, func(s *Summary) { s.Line++ }, func(s *Summary) { s.Title += " again" }} {
		*f = original
		change(f)
		if old == key("o/r", 3) {
			t.Fatal("changed coordinate or title reused a discussion")
		}
	}
}

func TestGitHubThreadPlanLimits(t *testing.T) {
	out := savedReportExample()
	out.Findings = make([]Summary, MaxFindingSummaries)
	for i := range out.Findings {
		out.Findings[i] = Summary{Path: strings.Repeat("文/", 76) + fmt.Sprint(i) + ".go", Line: i + 1, Severity: "medium", Title: strings.Repeat("範", 78), Confirms: 256}
	}
	_, shown, withheld, err := GitHubReportBody("o/r", 3, out, "findings")
	if err != nil || shown < 30 || withheld == 0 {
		t.Fatal("invalid size fixture")
	}
	p, err := GitHubThreadPlan("o/r", 3, out)
	if err != nil || p.Shown != shown || p.Withheld != withheld || len(p.Body) > githubReportLimit {
		t.Fatal("threaded and flat screening differ", err)
	}
	out.Findings = []Summary{{Title: "token = private", Path: "x.go", Line: 1, Severity: "high", Confirms: 2}}
	p, err = GitHubThreadPlan("o/r", 3, out)
	if err != nil || len(p.Threads) != 0 || p.Withheld != 1 || p.ReviewBody != "" || strings.Contains(p.Body, "x.go") || strings.Contains(p.Body, "### Discussions") || strings.Contains(p.Body, out.Findings[0].Title) {
		t.Fatal("empty thread plan exposed a file")
	}
	out.Head = "abcdef"
	if p, err = GitHubThreadPlan("o/r", 3, out); err == nil || p.Body != "" || len(p.Threads) != 0 {
		t.Fatal("invalid revision accepted")
	}
}

func TestGitHubThreadPlanBudgetsFinalLinks(t *testing.T) {
	const repo = "team/project"
	const number = 7
	for _, tc := range []struct {
		name     string
		prefix   string
		sameFile bool
		overflow bool
	}{
		{name: "short distinct paths", prefix: "src/"},
		{name: "one file", prefix: "src/", sameFile: true},
		{name: "long distinct paths", prefix: strings.Repeat("engine/", 29), overflow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := savedReportExample()
			out.Findings = make([]Summary, 100)
			for i := range out.Findings {
				name := fmt.Sprintf("f%02d.go", i)
				if tc.sameFile {
					name = "all.go"
				}
				out.Findings[i] = Summary{Path: tc.prefix + name, Line: i + 1, Severity: "high", Title: "Wrong sum", Confirms: 2}
			}
			// All findings pass flat screening. Only the final discussion
			// links put the long-path index over GitHub's report budget.
			if _, shown, _, err := GitHubReportBody(repo, number, out, "findings"); err != nil || shown != 100 {
				t.Fatal("fixture did not pass screening")
			}
			plan, err := GitHubThreadPlan(repo, number, out)
			if err != nil || plan.Shown != len(plan.Threads) || plan.Shown+plan.Withheld != 100 ||
				plan.Shown < 80 || (plan.Withheld > 0) != tc.overflow || len(plan.Body) > githubReportLimit ||
				strings.Count(plan.Body, "argus:link:") != plan.Shown {
				t.Fatalf("unexpected discussion budget: shown %d, withheld %d, error %v", plan.Shown, plan.Withheld, err)
			}
			for _, count := range []int{0, 1, plan.Shown - 1, plan.Shown} {
				links := make(map[int]string)
				for _, draft := range plan.Threads[:count] {
					links[draft.Index] = fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r%d", repo, number, math.MaxInt64-int64(draft.Index))
				}
				final := plan.linkedBody(links)
				if len(final) > githubReportLimit || strings.Contains(final, "argus:link:") ||
					strings.Count(final, "#discussion_r") != count || strings.Count(final, "Delivery unconfirmed") != plan.Shown-count ||
					strings.Contains(final, "Inline review incomplete") != (count < plan.Shown) {
					t.Fatalf("invalid linked summary with %d confirmed roots (%d bytes)", count, len(final))
				}
			}
		})
	}
}
