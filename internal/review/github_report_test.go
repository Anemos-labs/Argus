package review

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
)

func savedReportExample() Outcome {
	return Outcome{
		Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), Status: "partial", Restricted: true,
		Coverage: &ReviewCoverage{Paths: 16, Verified: 13, Binary: 1, Excluded: 2, Stop: "private status"},
		Message:  "private details", BaseRef: "private ref", Unresolved: 2,
		SupplyChain:    []policy.InputChange{{Path: "private file"}},
		PolicyFailures: []policy.Failure{{Name: "private rule"}, {Name: "private rule"}},
		Findings: []Summary{
			{Path: "src/b.go", Line: 12, Severity: "low", Title: "Missing input", Confirms: 2, SupportingModels: []string{"private model"}},
			{Path: "src/a file.go", Line: 5, Severity: "critical", Title: "Wrong result", Confirms: 4, AnchorKey: "private key"},
		},
	}
}

func TestGitHubReportBodySavedModes(t *testing.T) {
	out := savedReportExample()
	body, shown, withheld, err := GitHubReportBody("o/r", 3, out, "findings")
	if err != nil || shown != 2 || withheld != 0 || strings.Contains(body, "private") || strings.Contains(body, WalkthroughMarker) ||
		strings.Index(body, "Wrong result") > strings.Index(body, "Missing input") || out.Findings[0].Severity != "low" {
		t.Fatal("incorrect disclosure or order", err)
	}
	for _, want := range []string{"Partial review", "13 of 16 changed paths verified", "Dependency and build changes · **1** category", "Project rules requiring attention · **2**", "**2 confirmed findings** · 1 critical · 1 low",
		"/commit/" + out.Base, "/commit/" + out.Head, "[Wrong result](https://github.com/o/r/blob/" + out.Head + "/src/a%20file.go#L5)", "`src/a file.go:5` · 4 confirmations", "### Findings"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	slices.Reverse(out.Findings)
	again, _, _, err := GitHubReportBody("o/r", 3, out, "findings")
	if err != nil || again != body {
		t.Fatal("ordering changed")
	}
	out.Status = "completed"
	summary, shown, withheld, err := GitHubReportBody("o/r", 3, out, "summary")
	if err != nil || shown != 0 || withheld != 2 || !strings.Contains(summary, "2 withheld") || !strings.Contains(summary, "## Argus · 2 confirmed findings") ||
		!strings.Contains(summary, "1 critical · 1 low") {
		t.Fatal("invalid summary")
	}
	for _, unsafe := range []string{"private", "Missing input", "Wrong result", "src/", "/blob/"} {
		if strings.Contains(summary, unsafe) {
			t.Errorf("summary exposed %q", unsafe)
		}
	}
}

func TestGitHubReportTimeLimit(t *testing.T) {
	out := savedReportExample()
	out.Coverage = &ReviewCoverage{Paths: 3, Verified: 2, Completed: 1, Started: 2, Planned: 2, Stop: reviewTimeLimit,
		Omissions: []ReviewOmission{{Path: "private.go", Reason: "unverified"}}}
	if notice := out.coverageNotice(); notice != "Partial review." {
		t.Fatal("restricted check disclosed completion or coverage details")
	}
	for _, mode := range []string{"findings", "summary"} {
		body, _, _, err := GitHubReportBody("o/r", 3, out, mode)
		if err != nil || strings.Contains(body, "private") || !strings.Contains(body, "1 of 2 passes verified") ||
			!strings.Contains(body, "Time limit reached.") || !strings.Contains(body, "2 of 3 changed paths") {
			t.Fatal("authorized report omitted verified work or leaked private details")
		}
	}
	out.Coverage.Completed, out.Coverage.Stop = 0, "private status"
	body, _, _, err := GitHubReportBody("o/r", 3, out, "summary")
	if err != nil || strings.Contains(body, "private") || strings.Contains(body, "passes verified") || strings.Contains(body, "Time limit") {
		t.Fatal("inferred a timeout or completion count from an older record")
	}
}

func TestGitHubReportMissingFile(t *testing.T) {
	out := savedReportExample()
	c := out.Coverage
	c.Missing, c.OverLimit = 1, 1
	c.Omissions = []ReviewOmission{{Reason: "missing", Path: "private-example.go"}}
	body, _, _, err := GitHubReportBody("o/r", 3, out, "summary")
	if err != nil || !strings.Contains(body, "Git could not return the contents of 1 file.") ||
		strings.Contains(body, "private-example") || strings.Contains(body, "Changes excluded from full review") {
		t.Fatal("missing, duplicate or private gap details", err)
	}
	for _, invalid := range []int{-1, 2} {
		c.Missing = invalid
		if body, _, _, err = GitHubReportBody("o/r", 3, out, "summary"); err == nil || body != "" {
			t.Fatal("accepted bad missing count")
		}
	}
}

func TestGitHubReportBodyPartialCoverage(t *testing.T) {
	out := savedReportExample()
	c := out.Coverage
	c.Parallel, c.Ballots = true, &ballotCounts{}
	c.Planned, c.Started, c.Completed, c.Repacked, c.Rejected = 28, 27, 19, 4, 3
	c.DeletionRetries = 1
	for _, mode := range []string{"findings", "summary"} {
		body, _, _, err := GitHubReportBody("o/r", 3, out, mode)
		if err != nil || strings.Contains(body, "private") || strings.Contains(body, "27 of 28") {
			t.Fatalf("unexpected coverage %v", err)
		}
		for _, want := range []string{"3 unverified paths", "19 of 24 passes verified", "1 deletion retry", "3 below the verification threshold", "Binary or non-UTF-8 files skipped · **1**", "Changes excluded from full review · **2**"} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q", want)
			}
		}
	}
	c.Repacked = c.Planned + 1
	if body, _, _, err := GitHubReportBody("o/r", 3, out, "summary"); err == nil || body != "" {
		t.Fatal("impossible pass totals accepted")
	}
}

func TestGitHubReportBodyLiteralOperators(t *testing.T) {
	out := savedReportExample()
	out.Findings[0].Title = "x>y skips the final step"
	out.Findings[1].Title = "a[b] uses = instead of +="
	for _, title := range []string{"[link](relative)", "<em>unsafe", "token = private", "password=private", "a[b] = https://private.invalid"} {
		f := out.Findings[0]
		f.Title = title
		out.Findings = append(out.Findings, f)
	}
	body, shown, withheld, err := GitHubReportBody("o/r", 3, out, "findings")
	if err != nil || shown != 2 || withheld != 5 || strings.Contains(body, "private") ||
		!strings.Contains(body, "[x&gt;y skips the final step]") ||
		!strings.Contains(body, `[a\[b\] uses = instead of +=]`) {
		t.Fatalf("operator rendering lost or unsafe, %d shown and %d withheld, %v", shown, withheld, err)
	}
}

func TestGitHubReportBodyWithholdsUnsafeDetails(t *testing.T) {
	out := savedReportExample()
	valid := out.Findings[0]
	out.Findings = []Summary{valid}
	for _, value := range []string{"@team", "[text](https://private.invalid)", "token: private", "ghp_abcdef12345678", "<img>", "a\n## Header", "Sensitive text omitted", "direction\u202eright", "192.0.2.1", "\xff"} {
		a, b := valid, valid
		a.Path = value
		b.Title = value
		out.Findings = append(out.Findings, a, b)
	}
	for n := 237; n <= 240; n++ {
		f := valid
		f.Title = strings.Repeat("a ", n/2-1) + strings.Repeat("x", 2+n%2)
		out.Findings = append(out.Findings, f)
	}
	for _, name := range []string{"../outside.go", strings.Repeat("x/", 159) + "f", "foo\\bar"} {
		f := valid
		f.Path = name
		out.Findings = append(out.Findings, f)
	}
	body, shown, withheld, err := GitHubReportBody("o/r", 3, out, "findings")
	if err != nil || shown != 1 || withheld != len(out.Findings)-1 || strings.Count(body, "/blob/") != 1 || strings.Contains(body, "private") || strings.Contains(body, "@") {
		t.Fatalf("unsafe details included, shown %d withheld %d", shown, withheld)
	}
}

func TestGitHubReportBodyBoundsAndRevision(t *testing.T) {
	out := savedReportExample()
	for _, change := range []func(*Outcome){
		func(o *Outcome) { o.Head = o.Head[:8] }, func(o *Outcome) { o.Base = strings.Repeat("0", 40) }, func(o *Outcome) { o.Status = "failed" },
		func(o *Outcome) { o.Coverage = &ReviewCoverage{Paths: 1, Verified: 2} },
	} {
		modified := out
		change(&modified)
		if body, _, _, err := GitHubReportBody("o/r", 3, modified, "findings"); err == nil || body != "" {
			t.Fatal("invalid report accepted")
		}
	}
	for _, mode := range []string{"", "other"} {
		if _, _, _, err := GitHubReportBody("o/r", 3, out, mode); err == nil {
			t.Fatal("unknown mode accepted")
		}
	}
	for _, n := range []int{30, MaxFindingSummaries} {
		out.Findings = make([]Summary, n)
		for i := range out.Findings {
			out.Findings[i] = Summary{Path: strings.Repeat("文/", 76) + "a.go", Line: i + 1, Severity: "medium", Title: strings.Repeat("範", 78), Confirms: 256}
		}
		body, shown, withheld, err := GitHubReportBody("o/r", 3, out, "findings")
		if err != nil || !utf8.ValidString(body) || len(body) > 60000 || shown < 30 || shown+withheld != n || strings.Count(body, "/blob/") != shown || strings.Contains(body, fmt.Sprintf("· %d withheld", withheld)) != (withheld > 0) {
			t.Fatalf("incorrect report size %d shown %d withheld %d", len(body), shown, withheld)
		}
	}
}

func TestPublishGitHubReportUpsert(t *testing.T) {
	body, _, _, err := GitHubReportBody("o/r", 3, savedReportExample(), "findings")
	if err != nil {
		t.Fatal(err)
	}
	old := fixtureComment(8, "argus[bot]", githubReportMarker+"\nprevious")
	comments := []github.Comment{fixtureComment(1, "other[bot]", githubReportMarker), fixtureComment(2, "argus[bot]", WalkthroughMarker), fixtureComment(3, "argus[bot]", "quote\n"+githubReportMarker)}
	spoof := fixtureComment(4, "argus[bot]", githubReportMarker)
	spoof.Via = &github.AppInfo{ID: 4}
	comments = append(comments, spoof)
	var writes []string
	failed := false
	_, gh, _, _ := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			_ = json.NewEncoder(w).Encode(comments)
			return
		}
		writes = append(writes, r.Method+" "+r.URL.Path)
		var sent github.Comment
		if json.NewDecoder(r.Body).Decode(&sent) != nil || sent.Body != body {
			t.Error("wrong body")
		}
		if failed {
			http.Error(w, "private upstream message", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(fixtureComment(9, "argus[bot]", body))
	})
	publish := func(id int64) {
		t.Helper()
		got, err := PublishGitHubReport(t.Context(), gh, "o/r", 3, body)
		if id == 0 {
			if err == nil || got != "" || strings.Contains(err.Error(), "private") {
				t.Fatal("ambiguous delivery")
			}
			return
		}
		if err != nil || got != fmt.Sprintf("https://github.com/o/r/pull/3#issuecomment-%d", id) {
			t.Fatal("wrong GitHub link", got, err)
		}
	}
	publish(9)
	failed = true
	publish(0)
	comments = append(comments, old)
	publish(0)
	failed = false
	publish(8)
	comments[len(comments)-1].Body = body
	publish(8)
	comments = append(comments, fixtureComment(9, "argus[bot]", body))
	publish(0)
	if !slices.Equal(writes, []string{"POST /repos/o/r/issues/3/comments", "POST /repos/o/r/issues/3/comments", "PATCH /repos/o/r/issues/comments/8", "PATCH /repos/o/r/issues/comments/8"}) {
		t.Errorf("unexpected writes %v", writes)
	}
}

func TestGitHubReportContextCount(t *testing.T) {
	out := savedReportExample()
	out.Coverage = &ReviewCoverage{Paths: 2, Verified: 2, ContextTrimmed: 1}
	body, _, _, err := GitHubReportBody("o/r", 3, out, "summary")
	if err != nil || !strings.Contains(body, "2 of 2 changed paths verified") || !strings.Contains(body, "Optional surrounding lines omitted for **1** path.") {
		t.Fatal("missing context adjustment from coverage")
	}
	out.Coverage.ContextTrimmed = 3
	if _, _, _, err := GitHubReportBody("o/r", 3, out, "summary"); err == nil {
		t.Fatal("impossible coverage count accepted")
	}
}

func TestGitHubPartialGroupCountsOnly(t *testing.T) {
	out := savedReportExample()
	source := strings.Repeat("c", 40)
	c := &ReviewCoverage{Paths: 3, Verified: 2, PartialPasses: 1, Started: 2, Planned: 2, Rejected: 1, Parallel: true,
		Omissions: []ReviewOmission{{Path: "private.go", Reason: "unverified", Cause: "readers", Source: source}}}
	out.Coverage = c
	for _, mode := range []string{"summary", "findings"} {
		body, _, _, err := GitHubReportBody("o/r", 3, out, mode)
		if err != nil || !strings.Contains(body, "2 of 3 changed paths verified") || !strings.Contains(body, "Kept verified results from 1 partial pass") ||
			strings.Contains(body, "private") || strings.Contains(body, source) || strings.Contains(body, "readers") || strings.Contains(body, "0 of 2 passes verified") {
			t.Fatalf("wrong group totals or disclosed local reasons %v", err)
		}
	}
	for _, n := range []int{-1, 2} {
		c.PartialPasses = n
		if body, _, _, err := GitHubReportBody("o/r", 3, out, "summary"); err == nil || body != "" {
			t.Fatal("published impossible counts")
		}
	}
}

func TestGitHubReportMentionsLostTestCountsOnly(t *testing.T) {
	out := savedReportExample()
	out.LostTests = &codemap.LostTestLinks{Base: strings.Repeat("e", 40), Files: 3, Outside: 2,
		Examples: []codemap.EarlierTestPath{{Path: "unpublished.go", Route: []string{"retired_test.go", "forecast.go"}}}}
	for _, mode := range []string{"summary", "findings"} {
		body, _, _, err := GitHubReportBody("o/r", 3, out, mode)
		if err != nil || !strings.Contains(body, "3 files (2 outside the diff)") ||
			!strings.Contains(body, "Actual coverage may be unchanged") {
			t.Fatal("missing counts", err)
		}
		for _, private := range []string{"unpublished.go", "retired_test.go", "forecast.go", out.LostTests.Base} {
			if strings.Contains(body, private) {
				t.Fatal("published a link outside the finding list")
			}
		}
	}
}

func TestSavedTestActionUsesOnlyCountsAndValidatedCommits(t *testing.T) {
	t.Parallel()
	o := savedReportExample()
	o.Coverage.Binary = 0
	f := TestFocus{Base: o.Base, Head: o.Head, Tests: 4, Outside: 2, Edits: 3}
	o.TestFocus = &f
	command := "argus check --base " + o.Base + " --head " + o.Head + " --tests=first"
	plan, err := GitHubThreadPlan("o/r", 7, o)
	if err != nil || len(plan.Threads) != 2 || !strings.Contains(plan.Body, "\n\n### Discussions") {
		t.Fatal("invalid discussion plan", err)
	}
	check := func(b string) {
		t.Helper()
		if strings.Count(b, command) != 1 || !strings.Contains(b, "4 test files → 3 edited files") ||
			!strings.Contains(b, "2 test files are outside this PR") || !strings.Contains(b, "didn’t run tests") ||
			strings.Contains(b, "private") || strings.Count(b, "<details>") != strings.Count(b, "</details>") {
			t.Fatal("incorrect local test action", b)
		}
	}
	check(plan.Body)
	check(plan.linkedBody(nil))
	for _, mode := range []string{"findings", "summary"} {
		body, _, _, err := GitHubReportBody("o/r", 7, o, mode)
		if err != nil {
			t.Fatal(err)
		}
		check(body)
		if mode == "summary" && strings.Contains(body, "src/") {
			t.Fatal("leaked finding path")
		}
	}
	length := len(o.testSection(1024))
	if length == 0 || o.testSection(length-1) != "" || len(o.testSection(length)) != length {
		t.Fatal("exceeded comment budget")
	}
	for _, bad := range []func(*TestFocus){
		func(x *TestFocus) { x.Base = strings.Repeat("c", 40) },
		func(x *TestFocus) { x.Head = "malformed" },
		func(x *TestFocus) { x.Edits = 0 },
		func(x *TestFocus) { x.Edits = o.Coverage.Verified },
		func(x *TestFocus) { x.Outside = -1 },
		func(x *TestFocus) { x.Outside = x.Tests + 1 },
		func(x *TestFocus) { x.Tests = codemap.MaxTestRoutes + 1 },
	} {
		item := f
		bad(&item)
		o.TestFocus = &item
		if o.testSection(1024) != "" {
			t.Fatal("accepted invalid or stale counts", item)
		}
	}
	f.Base, f.Head = "invalid", strings.Repeat("0", 40)
	if f.section(f.Base, f.Head, 13, 1024, true, false) != "" {
		t.Fatal("unsafe command")
	}
}

func TestTestSuggestionsPrioritizeSpecificChangesAndLocalCommand(t *testing.T) {
	t.Parallel()
	o := savedReportExample()
	o.Status = "completed"
	o.Coverage = &ReviewCoverage{Verified: 3, Paths: 3}
	f := TestFocus{Base: o.Base, Head: o.Head, Tests: 2, Outside: 1, Edits: 1, OutsideEdits: 1, SharedEdits: 1}
	o.TestFocus = &f
	full := o.testSection(1024)
	if !strings.Contains(full, "1 unchanged test file → 1 edited file") ||
		!strings.Contains(full, "also link to the same file") {
		t.Fatal("missing one shared edit", full)
	}
	for room := 0; room <= len(full); room++ {
		body := o.testSection(room)
		if len(body) > room || body != "" && (!strings.Contains(body, "--tests=first") ||
			strings.Contains(body, "[!TIP]") && body != full) {
			t.Fatal("partial action or lost command", room, body)
		}
	}
	o.SuggestedCheck = &SuggestedCheck{Base: f.Base, Head: f.Head, Kind: codemap.GoParameters, Before: 2, After: 3}
	if body := o.testSection(2048); strings.Count(body, "[!TIP]") != 1 ||
		!strings.Contains(body, "**What to test**") || !strings.Contains(body, "1 test file is outside this PR") {
		t.Fatal("duplicated or lost the more specific suggestion", body)
	}
	o.SuggestedCheck = nil
	f.SharedEdits, f.Tests = 0, 1
	if body := o.testSection(2048); !strings.Contains(body, "**Check existing behavior**") ||
		strings.Contains(body, "Tests in this PR") {
		t.Fatal("claimed overlap without a changed test", body)
	}
	o.Status = "partial"
	if body := o.testSection(2048); strings.Contains(body, "[!TIP]") || !strings.Contains(body, "--tests=first") {
		t.Fatal("promoted a partial review", body)
	}
}

func TestTestFocusRejectsImpossibleRoutes(t *testing.T) {
	t.Parallel()
	o := savedReportExample()
	for _, c := range [][5]int{
		// total tests, unchanged tests, edits, edits with unchanged tests, shared
		{1, 1, 1, -1, 0}, {2, 1, 1, 1, -1}, {2, 0, 2, 1, 0},
		{2, 2, 2, 1, 0}, {2, 1, 2, 1, 2}, {2, 1, 1, 2, 1},
		{2, 2, 2, 2, 1}, {2, 1, 2, 2, 0}, {2, 1, 1, 0, 1},
		{2, 1, codemap.MaxTestRoutes, 1, 1},
	} {
		f := TestFocus{Base: o.Base, Head: o.Head, Tests: c[0], Outside: c[1], Edits: c[2], OutsideEdits: c[3], SharedEdits: c[4]}
		if f.valid(o.Base, o.Head, 100) {
			t.Error("accepted impossible counts", c)
		}
	}
}

func TestStaticGapsNeedTheFullLocalCheck(t *testing.T) {
	t.Parallel()
	out := savedReportExample()
	out.Coverage.Binary = 0
	out.Coverage.Withheld = 1
	for _, tests := range []bool{false, true} {
		if tests {
			out.TestFocus = &TestFocus{Base: out.Base, Head: out.Head, Tests: 1, Edits: 1}
		}
		body, _, _, err := GitHubReportBody("o/r", 7, out, "summary")
		if err != nil || !strings.Contains(body, "Find skipped files") ||
			strings.Contains(body, "--tests") || !strings.Contains(body, "argus check --base "+out.Base+" --head "+out.Head+"\n") ||
			strings.Contains(body, "and related tests") != tests {
			t.Fatal(err, body)
		}
	}
	out.TestFocus = nil
	out.Coverage.Withheld = 0
	out.Coverage.Stop = reviewTimeLimit
	if out.testSection(1024) != "" {
		t.Fatal("the local check cannot explain a timeout")
	}
}
