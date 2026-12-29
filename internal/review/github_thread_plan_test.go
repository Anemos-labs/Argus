package review

import (
	"encoding/json"
	"fmt"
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
	for _, want := range []string{githubReportMarker + "\n", "Partial review", "13 of 16 changed paths verified", "3 shown · 2 withheld", "https://github.com/o/r/pull/3/files", "Reply", "Resolve conversation", "outdated", "<details>", "</details>", "Reviewed files with findings · 2", "[`src/a file.go`](https://github.com/o/r/blob/" + out.Head + "/src/a%20file.go#L5) | 🔴 Critical | 2 |"} {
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
		out.Findings[i] = Summary{Path: strings.Repeat("文/", 76) + fmt.Sprint(i) + ".go", Line: i + 1, Severity: "medium", Title: strings.Repeat("範", 80), Confirms: 256}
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
	if err != nil || len(p.Threads) != 0 || p.Withheld != 1 || p.ReviewBody != "" || strings.Contains(p.Body, "x.go") || strings.Contains(p.Body, "<details>") {
		t.Fatal("empty thread plan exposed a file")
	}
	out.Head = "abcdef"
	if p, err = GitHubThreadPlan("o/r", 3, out); err == nil || p.Body != "" || len(p.Threads) != 0 {
		t.Fatal("invalid revision accepted")
	}
}
