package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/localcheck"
	"github.com/anemos-labs/argus/internal/review"
)

func invoke(t *testing.T, dir string, want int, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(t.Context(), dir, args, &stdout, &stderr)
	if code != want || (code == 2) != (stderr.Len() != 0) || (code == 2) != (stdout.Len() == 0) {
		t.Fatalf("args %v gave %d stdout %q stderr %q", args, code, stdout.String(), stderr.String())
	}
	if code == 2 {
		return stderr.String()
	}
	return stdout.String()
}

func TestOptionsDoNotRunAnImplicitCheck(t *testing.T) {
	sha := strings.Repeat("d", 40)
	for _, args := range [][]string{
		{"check", "--head", sha}, {"check", "--base", "main", "--head", sha, "--worktree"},
		{"scan", "--head", sha, "--staged"}, {"scan", "--head", sha, "--worktree"}, {"check", "--head", sha, "--staged"}, {"check", "--head", sha, "--unstaged"},
		{"check", "--plan", "private-example", "--head", sha}, {"scan", "--head", "--tests"},
		{"scan", "--head", sha, "--head", sha}, {"scan", "--head=private-example"}, {"check", "--base", "main", "--head"},
	} {
		out := invoke(t, t.TempDir(), 2, args...)
		if !strings.Contains(out, "--head") || strings.Contains(out, sha) || strings.Contains(out, "private-example") {
			t.Fatal("expected private guidance for an invalid --head option")
		}
	}
	for _, args := range [][]string{
		{"typo"}, {"scan", "--unstaged"}, {"check", "--staged", "--unstaged"}, {"check", "--base", "main", "--unstaged"},
		{"check", "--staged", "--worktree"}, {"scan", "--staged", "--worktree"}, {"check", "--worktree", "--unstaged"},
		{"check", "--plan="}, {"check", "--plan", "a", "--plan", "b"}, {"check", "--plan", "--staged"},
		{"check", "--plan", "a", "--worktree"},
		{"check", "--base", ""}, {"scan", "--fail-on-gaps"}, {"check", "unexpected-path"}, {"check", "--unknown"}, {"check", "--json"},
		{"scan", "--base="}, {"scan", "--base", "main", "--base", "topic"}, {"scan", "--base", "--json"},
		{"check", "--html"}, {"check", "--html", "--staged"}, {"scan", "--html", "-", "--json"}, {"check", "--html="},
		{"check", "--html", "one.html", "--html", "two.html"},
		{"check", "--coverage"}, {"scan", "--coverage="}, {"check", "--coverage", "--html", "new.html"},
		{"scan", "--test-coverage"}, {"scan", "--test-coverage="}, {"check", "--test-coverage", "test.py"},
		{"check", "--test-coverage", "=file.info"}, {"check", "--test-coverage", "test.py="},
		{"demo", "--json"}, {"demo", "--port", "9999"}, {"demo", "anything"},
		{"scan", "--tests", "--json"}, {"scan", "--tests", "--html", "-"}, {"check", "--tests", "--json"}, {"check", "--tests", "--html", "-"},
		{"check", "--tests=first", "--json"}, {"check", "--tests=first", "--html", "-"}, {"check", "--tests=first", "--task"},
	} {
		dir := t.TempDir()
		if out := invoke(t, dir, 2, args...); strings.Contains(out, dir) {
			t.Fatal("private path in error")
		}
	}
	for _, args := range [][]string{
		{"check", "--test-coverage=private-test.py"},
		{"scan", "--coverage", "one", "--test-coverage", "--json"},
	} {
		if out := invoke(t, t.TempDir(), 2, args...); strings.Contains(out, "private") || !strings.Contains(out, "--test-coverage") {
			t.Fatal("expected guidance for the missing test and report")
		}
	}
	if out := invoke(t, t.TempDir(), 2, "check", "--test-coverage", "test.py=a", "--coverage"); !strings.Contains(out, "--coverage") {
		t.Fatal("named the wrong option")
	}
}

func cliRepo(t *testing.T) (string, func(...string) string, func(string, string)) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.CommandContext(t.Context(), "git", args...)
		c.Dir = dir
		c.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1", "LC_ALL=C",
			"GIT_AUTHOR_NAME=Demo", "GIT_COMMITTER_NAME=Demo", "GIT_AUTHOR_EMAIL=demo@example.invalid", "GIT_COMMITTER_EMAIL=demo@example.invalid"}
		data, err := c.Output()
		if err != nil {
			t.Fatal("fixture", err)
		}
		return strings.TrimSpace(string(data))
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--template=", "-b", "main")
	return dir, git, write
}

func TestLocalSelections(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("price.ts", "export const amount = 3;\n")
	write("price.test.ts", "import './price';\n")
	git("add", "--all")
	if out := invoke(t, dir, 0, "scan", "--staged"); !strings.Contains(out, "Repository with staged changes") || !strings.Contains(out, "2 staged") {
		t.Fatal(out)
	}
	git("commit", "-m", "Start")
	git("switch", "-qc", "checkout")
	write("cart.ts", "export const items = 1;\n")
	git("add", "cart.ts")
	git("commit", "-m", "Cart")
	write("price.ts", "export const amount = 4;\n")
	git("add", "price.ts")
	write("price.ts", "export const amount = 3;\n")
	write("local.info", "TN:\nSF:price.ts\nDA:1,1\nend_of_record\n")

	staged := invoke(t, dir, 0, "check", "--base", "main", "--staged", "--tests")
	if !strings.Contains(staged, "Branch with staged changes") || !strings.Contains(staged, "1 committed  ·  1 staged") ||
		!strings.Contains(staged, "price.test.ts") || strings.Contains(staged, "unstaged") {
		t.Fatal(staged)
	}
	local := invoke(t, dir, 0, "check", "--worktree", "--base", "main", "--tests")
	if !strings.Contains(local, "Branch with tracked edits") || !strings.Contains(local, "price.ts  ·  Staged → Unstaged → No net change") ||
		strings.Contains(local, "price.test.ts") {
		t.Fatal(local)
	}
	out := invoke(t, dir, 0, "check", "--worktree")
	if !strings.Contains(out, "No changes") || !strings.Contains(out, "Staged and edited again") || out != invoke(t, dir, 0, "check") {
		t.Fatal(out)
	}
	for _, op := range []string{"check", "scan"} {
		for _, target := range []localcheck.LocalTarget{"", localcheck.Worktree, localcheck.Index} {
			args := []string{op, "--base", "main", "--json", "--coverage", "local.info"}
			if target != "" {
				args = append(args, "--"+string(target))
			}
			var got localcheck.Report
			raw := invoke(t, dir, 0, args...)
			if json.Unmarshal([]byte(raw), &got) != nil || got.Head != git("rev-parse", "HEAD") || got.Coverage == nil ||
				(got.Workspace == nil) != (target == "") || got.Workspace != nil && got.Workspace.Target != target ||
				(got.Comparison != nil) != (op == "scan") || (got.AfterTree == git("write-tree")) != (target == localcheck.Index) {
				t.Fatalf("wrong snapshot or coverage for %v", args)
			}
		}
	}
	if out := invoke(t, dir, 0, "scan", "--base", "main", "--worktree", "--tests"); !strings.Contains(out, "Branch scan") || !strings.Contains(out, "1 unstaged") {
		t.Fatal(out)
	}
}

func TestCLITextJSONAndExitCodes(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("price.ts", "export const amount = 3;\n")
	write("AGENTS.md", "# Reviews\nKeep amounts in cents.\n")
	write("cart.ts", "import {amount} from './price';\nexport const total = amount;\n")
	write("cart.test.ts", "import {total} from './cart';\nconsole.log(total);\n")
	git("add", "--all")
	git("commit", "-m", "Start")
	if out := invoke(t, dir, 0, "scan"); !strings.Contains(out, "Most shared files") || !strings.Contains(out, "3 files") {
		t.Fatal(out)
	}
	if out := invoke(t, dir, 0, "check"); !strings.Contains(out, "No changes") {
		t.Fatal(out)
	}
	if out := invoke(t, dir, 0, "check", "--html", "-"); !strings.HasPrefix(out, "<!doctype html>") || !strings.Contains(out, "No changes") {
		t.Fatal("expected an offline empty comparison")
	}
	rawPlan := `{"format":"argus-plan-v1","repo":"shop/example","number":1,"head":"` + git("rev-parse", "HEAD") + `","findings":[{"severity":"high","path":"price.ts","line":1}]}`
	write("fix.json", rawPlan)
	if out := invoke(t, dir, 0, "check", "--plan", "fix.json", "--fail-on-gaps"); !strings.Contains(out, "Same line") ||
		!strings.Contains(out, "cart.test.ts → cart.ts → price.ts") || strings.Contains(out, "No changes") || strings.Contains(out, "Review estimate") {
		t.Fatal(out)
	}
	invoke(t, dir, 2, "check", "--plan", "fix.json", "--base", "main")
	write("bad.json", strings.Replace(rawPlan, `"line":1`, `"line":55`, 1))
	if out := invoke(t, dir, 1, "check", "--plan", "bad.json", "--fail-on-gaps"); !strings.Contains(out, "Could not verify") {
		t.Fatal(out)
	}
	write("local.info", "TN:unpublished-run\nSF:price.ts\nDA:1,0\nend_of_record\n")
	if out := invoke(t, dir, 0, "scan", "--tests"); !strings.Contains(out, "No test priorities") || !strings.Contains(out, "--coverage FILE") {
		t.Fatal(out)
	}
	testFocus := invoke(t, dir, 0, "scan", "--tests", "--coverage", "local.info")
	if !strings.Contains(testFocus, "1. price.ts  ·  Missed line 1") || !strings.Contains(testFocus, "cart.test.ts → cart.ts → price.ts") ||
		strings.Contains(testFocus, "Most shared files") || strings.Contains(testFocus, "unpublished") {
		t.Fatal(testFocus)
	}
	if out := invoke(t, dir, 0, "check", "--coverage", "local.info"); !strings.Contains(out, "No changes") || strings.Contains(out, "Review estimate") {
		t.Fatal(out)
	}
	write("price.ts", "export const amount = 4;\n")
	write("local.xml", `<coverage><packages><package><classes><class filename="price.ts"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`)
	write("only.info", "TN:private-run\nSF:price.ts\nDA:1,1\nend_of_record\n")
	short := invoke(t, dir, 0, "check", "--tests=first", "--test-coverage", "cart.test.ts=only.info")
	if !strings.Contains(short, "Tests that reached edits (1)") || !strings.Contains(short, "Static test suggestions") || strings.Contains(short, "private-run") {
		t.Fatal(short)
	}
	observed := invoke(t, dir, 0, "check", "--tests", "--test-coverage", "cart.test.ts=local.xml", "--test-coverage", "cart.test.ts=only.info")
	for _, text := range []string{"Tests that reached edits (1)", "cart.test.ts  ·  1 file", "price.ts:1  ·  1 line", "Static test suggestions"} {
		if !strings.Contains(observed, text) || strings.Contains(observed, "private-run") {
			t.Fatal("missing test measurements or exposed report metadata", observed)
		}
	}
	if out := invoke(t, dir, 0, "scan", "--tests", "--test-coverage", "cart.test.ts=only.info"); !strings.Contains(out, "Tests with recorded hits (1)") {
		t.Fatal(out)
	}
	if out := invoke(t, dir, 2, "check", "--test-coverage", "private.ts=only.info"); strings.Contains(out, "private") || !strings.Contains(out, "tracked test") {
		t.Fatal(out)
	}
	missed := invoke(t, dir, 0, "check", "--coverage", "local.info", "--fail-on-gaps")
	if !strings.Contains(missed, "0 hit  ·  1 missed") || !strings.Contains(missed, "price.ts  ·  Missed line 1") {
		t.Fatal(missed)
	}
	combined := invoke(t, dir, 0, "check", "--plan", "fix.json", "--coverage", "local.info", "--coverage", "local.xml", "--json")
	var coverage localcheck.Report
	if json.Unmarshal([]byte(combined), &coverage) != nil || coverage.Coverage == nil || coverage.Coverage.Lines.Hit != 1 || coverage.Coverage.Lines.Missed != 0 || strings.Contains(combined, "unpublished-run") || strings.Contains(combined, "local.info") {
		t.Fatal(combined)
	}
	if result := invoke(t, dir, 2, "scan", "--coverage", "unpublished-input"); strings.Contains(result, "unpublished") || strings.Contains(result, dir) {
		t.Fatal("coverage filename in error")
	}
	target := filepath.Join(dir, "report.html")
	if out := invoke(t, dir, 0, "check", "--html", "report.html"); !strings.Contains(out, "Saved") || strings.Contains(out, "<!doctype") {
		t.Fatal("the CLI should confirm the file without echoing HTML")
	}
	doc, err := os.ReadFile(target)
	if err != nil || !bytes.HasPrefix(doc, []byte("<!doctype html>")) || !bytes.Contains(doc, []byte("cart.test.ts")) ||
		bytes.Contains(doc, []byte("export const")) || bytes.Contains(doc, []byte("Keep amounts")) || bytes.Contains(doc, []byte(dir)) {
		t.Fatal("expected an offline report without project source or checkout paths")
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("report permissions")
	}
	if out := invoke(t, dir, 2, "scan", "--html", target); !strings.Contains(out, "already exists") || strings.Contains(out, dir) {
		t.Fatal("unsafe overwrite")
	}
	if after, err := os.ReadFile(target); err != nil || !bytes.Equal(doc, after) {
		t.Fatal("existing file changed")
	}
	if out := invoke(t, dir, 2, "scan", "--html", "missing/name.html"); !strings.Contains(out, "writable") {
		t.Fatal("missing directory")
	}
	var checked localcheck.Report
	raw := invoke(t, dir, 0, "check", "--plan", filepath.Join(dir, "fix.json"), "--json")
	if json.Unmarshal([]byte(raw), &checked) != nil || checked.FollowUp == nil || checked.FollowUp.Findings[0].Status != "edited" || strings.Contains(raw, "export const") ||
		checked.TestPlan == nil || len(checked.TestPlan.First) != 1 || checked.TestPlan.First[0].Path != "cart.test.ts" || len(checked.TestPlan.Unlinked) != 0 {
		t.Fatal(raw)
	}
	focused := invoke(t, dir, 0, "check", "--tests", "--coverage", "local.info")
	if !strings.Contains(focused, "Tests to run first (1 of 1)") || !strings.Contains(focused, "cart.test.ts → cart.ts → price.ts") ||
		!strings.Contains(focused, "Missed line 1") || !strings.Contains(focused, "No tests ran") || strings.Contains(focused, "Context preview") || strings.Contains(focused, "Callers to inspect") {
		t.Fatal("unexpected test-only output", focused)
	}
	if out := invoke(t, dir, 0, "check"); !strings.Contains(out, "Context preview  ·  Parallel passes 1/1") ||
		!strings.Contains(out, "3 files outside your edits  ·  Code 1  ·  Tests 1  ·  Docs and guides 1") ||
		!strings.Contains(out, "cart.test.ts:1-2 → cart.ts → price.ts") || !strings.Contains(out, "Linked to an edit") ||
		!strings.Contains(out, "AGENTS.md:1-2") || !strings.Contains(out, "Guidance") || strings.Contains(out, "Keep amounts") {
		t.Fatal("expected a source-free context preview", out)
	}
	write("price.ts", "export const amount = 3;\n")
	git("rm", "-q", "price.ts")
	write("image.bin", "\x00opaque")
	write("snapshot.go", "package sample\n")
	git("add", "image.bin", "snapshot.go")
	for _, mode := range []string{"--staged", ""} {
		args := []string{"check"}
		if mode != "" {
			args = append(args, mode)
		}
		text := invoke(t, dir, 0, args...)
		for _, s := range []string{"Review gaps", "image.bin", "cart.ts → price.ts", "cart.test.ts → cart.ts → price.ts", "previous revision"} {
			if !strings.Contains(text, s) {
				t.Fatal("missing", s, text)
			}
		}
		raw := invoke(t, dir, 1, append(args, "--json", "--fail-on-gaps")...)
		short := invoke(t, dir, 1, append(args, "--tests=first", "--fail-on-gaps")...)
		if !strings.Contains(short, "Review gaps") || !strings.Contains(short, "Binary or invalid text.") || !strings.Contains(short, "Removed or renamed") || strings.Contains(short, "opaque") {
			t.Fatal(short)
		}
		focused := invoke(t, dir, 1, append(args, "--tests", "--fail-on-gaps")...)
		for _, s := range []string{"evidence is incomplete", "image.bin  ·  Outside the map", "price.ts  ·  Removed or renamed",
			"snapshot.go  ·  Skipped because of its file or folder name", "previous revision"} {
			if !strings.Contains(focused, s) || strings.Contains(focused, "Tests to run first") {
				t.Fatal(s, focused)
			}
		}
		gaps := invoke(t, dir, 1, append(args, "--html", "-", "--fail-on-gaps")...)
		if !strings.Contains(gaps, "Binary or invalid text.") || !strings.Contains(gaps, "image.bin") || strings.Contains(gaps, "opaque") {
			t.Fatal("missing review gap or included binary content")
		}
		var result localcheck.Report
		if !json.Valid([]byte(raw)) || json.Unmarshal([]byte(raw), &result) != nil || result.Version != 1 || len(result.Tests) != 1 ||
			result.Review.Binary != 1 || !result.Gaps || strings.Contains(raw, "opaque") {
			t.Fatal("invalid JSON report")
		}
	}
	if text := invoke(t, dir, 0, "check", "--unstaged", "--fail-on-gaps"); !strings.Contains(text, "No changes") {
		t.Fatal(text)
	}
	git("rm", "-qf", "image.bin")
	if text := invoke(t, dir, 0, "check", "--staged", "--fail-on-gaps"); !strings.Contains(text, "removed module") {
		t.Fatal(text)
	}
	git("restore", "--staged", "--worktree", "price.ts")
	git("rm", "-q", "cart.test.ts")
	write("price.ts", "import './cart'\n")
	git("add", "price.ts")
	git("commit", "-qm", "Link cart")
	links := invoke(t, dir, 0, "check", "--tests", "--base", "HEAD~1")
	if !strings.Contains(links, "Lost test links  ·  2 files  ·  1 outside the diff") ||
		!strings.Contains(links, "Before  ·  cart.test.ts → cart.ts → price.ts") {
		t.Fatal("test order lost the old path to an affected file", links)
	}
	output := invoke(t, dir, 0, "scan", "--base", "HEAD~1", "--coverage", "local.info")
	focus := invoke(t, dir, 0, "scan", "--tests", "--base", "HEAD~1", "--coverage", "local.info")
	for _, phrase := range []string{"1. price.ts  ·  Missed line 1", "2. cart.ts  ·  Lost test link", "Earlier test path  ·  cart.test.ts → cart.ts → price.ts"} {
		if !strings.Contains(focus, phrase) {
			t.Fatal("expected", phrase, focus)
		}
	}
	for _, phrase := range []string{"Branch scan · ", "1 newly seen", "Newly seen ·", "2 files lost a route", "cart.test.ts → cart.ts → price.ts", "only to the selected commit"} {
		if !strings.Contains(output, phrase) {
			t.Fatal("expected", phrase, output)
		}
	}
	var compared localcheck.Report
	docJSON := invoke(t, dir, 0, "scan", "--base=HEAD^", "--json")
	if json.Unmarshal([]byte(docJSON), &compared) != nil || compared.Scope != localcheck.Scan || compared.Comparison == nil ||
		len(compared.Comparison.Lost) != 2 || len(compared.Checks) != 1 || compared.Checks[0].Status != "new" {
		t.Fatal("expected a complete branch scan", docJSON)
	}
	if text := invoke(t, dir, 0, "scan", "--base", "HEAD"); !strings.Contains(text, "1 same") || strings.Contains(text, "What to check") {
		t.Fatal("identical branches should summarize previous issues once", text)
	}
	if text := invoke(t, dir, 2, "scan", "--base", "absent", "--json"); !strings.Contains(text, "--base needs a valid branch or commit") || strings.Contains(text, "absent") {
		t.Fatal("missing local revision", text)
	}
	git("restore", "--source=HEAD^", "--staged", "--worktree", "cart.test.ts", "price.ts")
	git("commit", "-qm", "Restore tests")
	// Inspect a pair from the previous PR without changing this checkout.
	tip, base := git("rev-parse", "HEAD^"), git("rev-parse", "HEAD~2")
	shallow := filepath.Join(dir, ".git", "shallow")
	if err := os.WriteFile(shallow, []byte(tip+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if text := invoke(t, dir, 2, "check", "--base", base, "--head", tip, "--tests"); !strings.Contains(text, "shallow clone") || !strings.Contains(text, "Fetch more history") || strings.Contains(text, tip) {
		t.Fatal("shallow report did not explain missing history", text)
	}
	if err := os.Remove(shallow); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"check", "scan"} {
		var selected localcheck.Report
		raw := invoke(t, dir, 0, verb, "--base", base, "--head", tip, "--json")
		if json.Unmarshal([]byte(raw), &selected) != nil || selected.BaseCommit != base || selected.Head != tip || selected.MergeBase != base {
			t.Fatal("lost selected commits in", verb)
		}
		if text := invoke(t, dir, 0, verb, "--base", base, "--head="+tip, "--tests"); !strings.Contains(text, base[:8]+" → "+tip[:8]) {
			t.Fatal("test plan does not identify the selected commits")
		}
	}
	rechecked := invoke(t, dir, 0, "scan", "--base", "HEAD^")
	if !strings.Contains(rechecked, "Current route  ·  cart.test.ts → cart.ts → price.ts") ||
		!strings.Contains(rechecked, "Earlier only  ·  Import loop  ·  cart.ts, price.ts") {
		t.Fatal("expected the new route and the previous loop", rechecked)
	}
}

func TestTextLimitsKeepFullCounts(t *testing.T) {
	p := localcheck.Report{Scope: localcheck.Scan, Head: strings.Repeat("a", 40), Map: &localcheck.MapStats{Partial: true}}
	for range 10 {
		p.Checks = append(p.Checks, localcheck.Check{Path: "src/one.ts", Kind: "import_cycle", Related: []string{"a", "b", "c", "d", "e", "f"}, Message: "Check this."})
	}
	text := render(p)
	if strings.Count(text, "Check this.") != 8 || !strings.Contains(text, "+ 2 more in --json") || !strings.Contains(text, "mapping was incomplete") || !strings.Contains(text, "… +1") {
		t.Fatal(text)
	}
}

func TestHistoryTextDoesNotAddStaticTests(t *testing.T) {
	f := codemap.EditedPath{Path: "cart.ts", Edits: 6}
	o := codemap.EditedPath{Path: "tests/order.cjs", Test: true, Edits: 5}
	p := localcheck.Report{Scope: localcheck.Scan, Head: strings.Repeat("a", 40), Map: &localcheck.MapStats{Files: 2, Tests: 1, Tentative: 2},
		Patterns: &codemap.ChangePatterns{Compared: 10, Broad: 2, Often: []codemap.EditedPath{f, o},
			Together: []codemap.EditedPair{{File: f, Other: o, Shared: 4}}}}
	text := render(p)
	for _, part := range []string{"10 recent commits compared", "2 broad changes skipped", "Frequently edited",
		"Consider running tests/order.cjs", "4 of 6 edits to cart.ts", "0 links"} {
		if !strings.Contains(text, part) {
			t.Fatal(text)
		}
	}
	for _, output := range []string{text, renderText(p, allTests)} {
		if !strings.Contains(output, "2 possible Go links left out because multiple files matched.") || strings.Contains(output, "incomplete") {
			t.Fatal(output)
		}
	}
	if len(p.Tests) > 0 {
		t.Fatal("static suggestions include historical test")
	}
}

func TestReportSeparatesLiteralPathsAndExecutableAssets(t *testing.T) {
	path := "src/@@script@@<a>&\"'.ts"
	r := localcheck.Report{
		Scope: localcheck.Staged, Review: &review.ChangePreview{Paths: 1}, Map: &localcheck.MapStats{},
		Changes: []localcheck.Change{{Path: path}}, Checks: []localcheck.Check{{Path: path, Message: "Check the test."}},
	}
	var b bytes.Buffer
	if err := writeHTML(&b, r); err != nil {
		t.Fatal(err)
	}
	output := b.String()
	_, data, ok := strings.Cut(output, `<script type="application/json" id="data">`)
	data, _, _ = strings.Cut(data, "</script>")
	var decoded struct{ Report localcheck.Report }
	if !ok || strings.Contains(data, "<") || !strings.Contains(output, "@@script@@&lt;a&gt;&amp;") ||
		json.Unmarshal([]byte(data), &decoded) != nil || len(decoded.Report.Changes) != 1 || decoded.Report.Changes[0].Path != path {
		t.Fatal("literal path did not survive as data")
	}
	for _, tag := range []string{"script", "style"} {
		_, embedded, found := strings.Cut(output, "<"+tag+">")
		embedded, _, _ = strings.Cut(embedded, "</"+tag+">")
		_, digest := inlineAsset(embedded)
		if !found || !strings.Contains(output, tag+"-src 'sha256-"+digest+"'") || strings.Contains(embedded, path) {
			t.Fatal("unbound asset", tag)
		}
	}
}

func TestReviewGroupsDistinguishFilteredAndUnsampledPasses(t *testing.T) {
	c := &review.ChangePreview{
		ParallelPasses: 4,
		Groups: &review.GroupPreview{
			Passes: []review.PassPreview{{Changes: []int{1, 3}, NoExcerpts: "screened"}, {Changes: []int{2}, NoExcerpts: "size"}, {Changes: []int{0}}, {Changes: []int{4}, OtherFilesOnly: true}},
			Links:  [][2]int{{1, 3}, {0, 1}}, Across: 1, Limited: true,
		},
		Context: &review.ContextPreview{SearchSkipped: true, Passes: []review.ContextPass{{Number: 1}, {Number: 2}}},
	}
	var text strings.Builder
	contextPreview(&text, c)
	for _, want := range []string{"1 direct link within passes", "1 across passes", "sample is incomplete",
		"Pass 1  ·  2 files  ·  Privacy screening", "Pass 2  ·  1 file  ·  The diff uses", "Pass 4  ·  1 file  ·  Supporting code can come from other files only.", "No excerpt search"} {
		if !strings.Contains(text.String(), want) {
			t.Fatal("missing", want, text.String())
		}
	}
	if strings.Contains(text.String(), "0 searchable") || strings.Contains(text.String(), "Pass 3  ·") {
		t.Fatal("invented sample", text.String())
	}
}

func TestLocalCheckShowsSharedLocationsWithoutSource(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("lib.ts", "export const price = 4\n")
	write("cart.ts", "import {price} from './lib';\nexport const total = price\n")
	git("add", "--all")
	git("commit", "-m", "Start")
	lines := strings.Repeat("// details of this calculation\n", 490)
	write("lib.ts", lines+"export const price = 8\n")
	write("cart.ts", "import {price} from './lib';\n"+lines+"export const total = price * 2\n")
	git("add", "--all")
	text := invoke(t, dir, 0, "check", "--staged")
	for _, want := range []string{"Changes from 2 files shared across passes", "Edit at line 491 linked to cart.ts", "Edit at line 492 linked to lib.ts"} {
		if !strings.Contains(text, want) {
			t.Error("missing", want)
		}
	}
	data := invoke(t, dir, 0, "check", "--staged", "--json")
	var report localcheck.Report
	if json.Unmarshal([]byte(data), &report) != nil || report.Review == nil || report.Review.Context == nil ||
		report.Review.Context.Files == nil || report.Review.Context.Files.LinkedEdits != 2 ||
		strings.Contains(data, "export const") || strings.Contains(data, "details of this calculation") {
		t.Fatal("invalid context summary")
	}
}

func TestLocalReviewWithOneOversizedFile(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("sum.ts", "export const value=1\n")
	git("add", "--all")
	git("commit", "-m", "Start")
	write("archive.md", strings.Repeat("x", 2<<20+1))
	write("sum.ts", "export const value=2\n")
	git("add", "--all")
	text := invoke(t, dir, 0, "check", "--staged")
	for _, want := range []string{"Argus can review 1 of 2 changed files.", "archive.md", "exceeded the byte limit", "Parallel passes 1", "Standard passes 1"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
	report := func() *review.ChangePreview {
		t.Helper()
		data := invoke(t, dir, 1, "check", "--json", "--staged", "--fail-on-gaps")
		var r localcheck.Report
		if json.Unmarshal([]byte(data), &r) != nil || r.Review == nil || !r.Gaps || strings.Contains(data, "export const") {
			t.Fatal("expected a source-free report with gaps")
		}
		return r.Review
	}
	p := report()
	if p.InventoryComplete || p.FileListIncomplete || p.Excluded != 1 || p.Binary != 0 || len(p.Omissions) != 1 ||
		p.Omissions[0].Reason != "size" || p.ParallelPasses != 1 || p.Context == nil || len(p.Context.Passes) != 1 {
		t.Fatal(p)
	}
	write("hidden\nname", "unlisted")
	git("add", "--all")
	blocked := report()
	if !blocked.FileListIncomplete || blocked.ParallelPasses != 0 || blocked.Context != nil {
		t.Fatal("incomplete list was reviewed")
	}
	if text := invoke(t, dir, 0, "check", "--staged"); !strings.Contains(text, "could not list every changed path") || strings.Contains(text, "hidden") {
		t.Fatal("unexpected path or missing explanation")
	}
}

func TestPreviewRedactedFileIsStillReviewable(t *testing.T) {
	p := &review.ChangePreview{Paths: 1, Excluded: 1, Redacted: 1, ParallelPasses: 1}
	if got := gapSummary(p); !strings.Contains(got, "1 file in part") {
		t.Fatalf("partial file hidden: %s", got)
	}
	if got := describe(review.ReviewOmission{Reason: "redacted"}); !strings.Contains(got, "visible edits") {
		t.Fatal(got)
	}
	p.Redacted = 0
	if !strings.Contains(gapSummary(p), "No files") {
		t.Fatal("suggested reviewing a withheld file")
	}
}

func TestPreviewGapDetailsStayWithTheirFiles(t *testing.T) {
	gaps := []review.ReviewOmission{
		{Path: "one.go", Reason: "withheld", Cause: "assignment"},
		{Path: "two.go", Reason: "withheld", Cause: "removed"},
		{Path: "three.go", Reason: "redacted", Cause: "tail", Line: 21},
		{Path: "four.go", Reason: "redacted", Cause: "rows", Line: 17},
		{Path: "five.go", Reason: "redacted", Cause: "blocks", Line: 2},
		{Path: "six.sql", Reason: "withheld", Cause: "file_type"},
		{Path: "seven.ts", Reason: "withheld", Cause: "boundary"},
		{Path: "eight.md", Reason: "withheld", Cause: "example"},
		{Path: "nine.ts", Reason: "withheld", Cause: "additional_match"},
		{Path: "ten.go", Reason: "withheld", Cause: "private_path"},
		{Path: "eleven.png", Reason: "binary", Cause: "image"},
		{Path: "twelve.pdf", Reason: "binary", Cause: "pdf"},
	}
	r := localcheck.Report{Map: &localcheck.MapStats{}, Review: &review.ChangePreview{Paths: len(gaps), Excluded: len(gaps) - 2, Binary: 2, Redacted: 3, Omissions: gaps}}
	var doc bytes.Buffer
	if err := writeHTML(&doc, r); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"password or token", "removed line", "stops before", "visible edits", "starting here", "file type", "where a private value ends", "new Markdown", "Other text", "at this path", "cropping", "page count"} {
		msg := describe(gaps[i])
		if !strings.Contains(msg, want) || !strings.Contains(doc.String(), `"`+gaps[i].Path+`":"`+msg+`"`) {
			t.Fatal("wrong file advice", msg)
		}
	}
}
