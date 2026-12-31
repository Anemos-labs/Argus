package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/localcheck"
	"github.com/anemos-labs/argus/internal/review"
)

func readTask(t *testing.T, text string) []taskTarget {
	t.Helper()
	var rows []taskTarget
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "{") {
			var row taskTarget
			if err := json.Unmarshal([]byte(line), &row); err != nil || row.Path == "" {
				t.Fatal("invalid task record", line)
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func TestTaskKeepsTestsTogetherAndAccountsForEveryFile(t *testing.T) {
	r := localcheck.Report{Scope: localcheck.Scan}
	add := func(path string, test int) {
		f := codemap.ScanFile{Path: path, Test: test == -1}
		if test > 0 {
			f.TestDistance, f.Callers = 1, []int{test}
		}
		r.Files = append(r.Files, f)
	}
	for i := range 15 {
		add(fmt.Sprintf("a%d.ts", i), 0)
	}
	add("b.ts", 17)
	add("c.ts", 17)
	add("suite.test.ts", -1)
	add("zz.test.ts", -1)
	tasks := prepareTasks(r)
	rows := readTask(t, strings.Join(tasks.Records, "\n"))
	if len(rows) != 19 || rows[15].Path != "zz.test.ts" || rows[16].Test != "suite.test.ts" ||
		rows[17].Path != "suite.test.ts" || rows[18].Test != "suite.test.ts" {
		t.Fatal(tasks.Records)
	}
	for i := range 50 {
		add(fmt.Sprintf("d%d.ts", i), 17)
	}
	tasks = prepareTasks(r)
	seen := map[string]bool{}
	for part := range slices.Chunk(tasks.Records, tasks.Size) {
		rows = readTask(t, strings.Join(part, "\n"))
		for _, row := range rows {
			if seen[row.Path] || row.Test != "" && !slices.ContainsFunc(rows, func(f taskTarget) bool { return f.Path == row.Test && f.TestFile }) {
				t.Fatal("duplicate or cross-task reference", row)
			}
			seen[row.Path] = true
		}
	}
	if len(seen) != len(r.Files) {
		t.Fatal("lost a file", len(seen))
	}
}

func TestTaskRechecksTheSelectedTrees(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("price.ts", "export const amount = 1;\n")
	write("cart.ts", "import './price';\n")
	write("cart.test.ts", "import './cart';\n")
	git("add", "--all")
	git("commit", "-m", "Start")
	base := git("rev-parse", "HEAD")
	git("switch", "-qc", "checkout")
	write("price.ts", "export const amount = 2;\n")
	git("add", "price.ts")
	git("commit", "-m", "Update price")
	head := git("rev-parse", "HEAD")
	write("price.ts", "export const amount = 3;\n")
	git("add", "price.ts")
	write("price.ts", "export const amount = 4;\n")
	write("local.info", "TN:local-run\nSF:price.ts\nDA:1,0\nend_of_record\n")
	write("fix.json", `{"format":"argus-plan-v1","repo":"shop/example","number":1,"head":"`+base+`","findings":[{"severity":"high","path":"price.ts","line":1}]}`)
	for _, tc := range []struct{ from, recheck string }{
		{"check --base main", "check --base " + base + " --head " + head},
		{"check --plan fix.json", "check --base " + base + " --worktree"},
		{"check --unstaged", "check --unstaged"},
		{"check --staged --coverage local.info", "check --staged"},
		{"scan --base main --staged", "scan --base " + base + " --staged"},
		{"scan", "scan --head " + head},
	} {
		t.Run(tc.from, func(t *testing.T) {
			text := invoke(t, dir, 0, strings.Fields(tc.from+" --task")...)
			if !strings.Contains(text, "`argus "+tc.recheck+" --json`") ||
				strings.Contains(text, "amount") || strings.Contains(text, "fix.json") || strings.Contains(text, "shop/example") ||
				strings.Contains(text, "local.info") || strings.Contains(text, "local-run") {
				t.Fatal(text)
			}
			var result localcheck.Report
			data := invoke(t, dir, 0, strings.Fields(tc.recheck+" --json")...)
			if err := json.Unmarshal([]byte(data), &result); err != nil || !strings.Contains(text, "beforeTree "+result.BeforeTree) ||
				!strings.Contains(text, "afterTree  "+result.AfterTree) {
				t.Fatal("snapshot mismatch", text)
			}
			rows := readTask(t, text)
			if strings.HasPrefix(tc.from, "scan") {
				if len(rows) != 3 || !strings.Contains(text, `"testFile":true`) {
					t.Fatal(text)
				}
				return
			}
			if len(rows) != 1 || rows[0].Path != "price.ts" || rows[0].Test != "cart.test.ts" || rows[0].Caller != "cart.ts" ||
				!slices.Equal(rows[0].AfterLines, []int{1}) {
				t.Fatal(text)
			}
			if strings.Contains(tc.from, "--coverage") != slices.Contains(rows[0].Check, "misses in imported coverage") ||
				strings.Contains(tc.from, "--plan") != (len(rows[0].Plan) == 1) {
				t.Fatal(text)
			}
		})
	}
}

func TestTaskUsesOnlyEligiblePaths(t *testing.T) {
	r := localcheck.Report{
		Changes: []localcheck.Change{
			{Path: "mixed.ts"}, {Path: "old.ts", Deleted: true}, {Path: "omitted.ts"}, {Path: ".env"},
			{Path: ".github/workflows/ci.yml"}, {Path: "lib/ok.ts", TestRoute: []string{"mixed.ts", "lib/ok.ts"}},
			{Path: ".github/workflows/.hidden.yml"}, {Path: "logs/old.txt"}, {Path: "trimmed.ts"},
		},
		Review: &review.ChangePreview{Groups: &review.GroupPreview{Passes: []review.PassPreview{
			{Changes: []int{0}, NoExcerpts: "screened"},
			{Changes: []int{1}, NoExcerpts: "size"},
			{Changes: []int{0, 3, 4, 5, 6, 7, 8}},
			{Changes: []int{8}, OtherFilesOnly: true},
		}}},
		Callers: []localcheck.Impact{{Path: "omitted.ts", Route: []string{"omitted.ts", "lib/ok.ts"}}},
	}
	tasks := prepareTasks(r)
	rows := readTask(t, strings.Join(tasks.Records, "\n"))
	if tasks.Omitted != 6 || len(rows) != 3 || !rows[0].Removed || rows[0].Path != "old.ts" ||
		rows[1].Path != ".github/workflows/ci.yml" || rows[2].Path != "lib/ok.ts" || rows[2].Test != "" || rows[2].Caller != "" {
		t.Fatal(tasks)
	}
}

func TestTaskEmptyAndExcluded(t *testing.T) {
	dir, git, write := cliRepo(t)
	git("commit", "--allow-empty", "-m", "Start")
	if out := invoke(t, dir, 0, "check", "--task", "--fail-on-gaps"); !strings.Contains(out, "No matching files") {
		t.Fatal(out)
	}
	write(".settings.txt", "not included\n")
	git("add", ".settings.txt")
	if out := invoke(t, dir, 1, "check", "--task", "--fail-on-gaps"); !strings.Contains(out, "No eligible files") || strings.Contains(out, ".settings") {
		t.Fatal(out)
	}
	for _, flag := range []string{"--tests", "--json", "--html=-"} {
		for _, cmd := range []string{"check", "scan"} {
			invoke(t, dir, 2, cmd, flag, "--task")
		}
	}
}
