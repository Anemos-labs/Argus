package review

import (
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/codemap"
)

// TestFocus describes a sample of static references, never executed coverage.
// The saved report can suggest a local command without listing test names,
// paths outside the PR, graph edges or source text.
type TestFocus struct {
	Base    string `json:"base"`
	Head    string `json:"head"`
	Tests   int    `json:"tests"`
	Outside int    `json:"outside"` // sampled test files outside this PR
	Edits   int    `json:"edits"`
}

func (r *reviewContext) prepareTestFocus(report *Report, out *Outcome, remaining map[string]int) {
	out.TestFocus = nil
	out.SuggestedCheck = nil
	report.brief.check = nil
	report.brief.checkAt = Cite{}
	if r == nil || r.library == nil || r.head == "" || r.head != out.Head || report.Commit != out.Head ||
		out.Coverage == nil || out.Coverage.Verified == 0 {
		return
	}
	// A report can contain several sections for the same file. All
	// must have passed, even if they landed in separate assignments.
	edits := map[string]bool{}
	var roots []string
	for _, edit := range report.Changes {
		name := edit.File
		left, ok := remaining[name]
		if !ok || left != 0 || edits[name] || !r.files.paths[name].edited || r.excluded[name] ||
			len(edit.Lines) == 0 || edit.Lines[0][0] < 1 || !r.library.Contains(name) {
			continue
		}
		edits[name] = true
		if !r.links.IsTest(r.head, name) {
			roots = append(roots, name)
		}
	}
	slices.Sort(roots)
	r.suggestCheck(report, out, roots)
	eligible := func(name string) bool {
		if edits[name] {
			return true
		}
		// Files outside the diff need an actual HEAD excerpt. A search
		// suggestion, map entry or historical excerpt cannot count.
		item := r.files.paths[name]
		return !item.edited && (item.kind == "source" || item.kind == "test") && !r.excluded[name] && r.library.Contains(name)
	}
	tests, targets := map[string]bool{}, map[string]bool{}
	focus := TestFocus{Base: out.Base, Head: out.Head}
	for _, route := range r.links.Routes(r.head, roots, eligible) {
		test := route[0]
		if !edits[test] && !tests[test] {
			focus.Outside++
		}
		tests[test] = true
		targets[route[len(route)-1]] = true
	}
	focus.Tests, focus.Edits = len(tests), len(targets)
	if focus.valid(out.Base, out.Head, out.Coverage.Verified) {
		out.TestFocus = &focus
	}
}

func (f *TestFocus) valid(base, head string, verified int) bool {
	return f != nil && f.Base == base && f.Head == head && localPair(base, head) &&
		f.Tests >= 1 && f.Tests <= codemap.MaxTestRoutes && f.Outside >= 0 && f.Outside <= f.Tests &&
		f.Edits >= 1 && f.Edits <= codemap.MaxTestRoutes && f.Edits+f.Tests-f.Outside <= verified
}

func localPair(base, head string) bool {
	return base != head && objectID.MatchString(base) && objectID.MatchString(head) &&
		strings.Trim(base, "0") != "" && strings.Trim(head, "0") != ""
}

// A local check can explain static exclusions, but has no provider
// results and cannot diagnose a missing vote or an expired deadline.
func (c *ReviewCoverage) localGaps() bool {
	return c != nil && c.Verified < c.Paths && !c.knownBinaries() &&
		(c.Withheld > 0 || c.Redacted > 0 || c.OverLimit > 0 || c.Unsupported > 0 || c.Binary > 0)
}

// Keep the command optional. Findings, discussion links and the local
// fix plan all take priority when a comment approaches GitHub's limit.
func (f *TestFocus) section(base, head string, verified, room int, gaps bool) string {
	if room <= 0 || !localPair(base, head) || verified < 0 {
		return ""
	}
	var label, detail, flags string
	if gaps {
		label = "Find skipped files locally"
		detail = "See which changes hit a privacy, file type or size limit. Local settings can differ from the PR review."
	}
	if f.valid(base, head, verified) {
		if gaps {
			label = "Find skipped files and related tests"
		} else {
			label = "Find tests to run"
			detail = "See up to eight tests to try first and which edits they reach. Local results can differ."
			flags = " --tests=first"
		}
		label += fmt.Sprintf(" · %d test %s → %d edited %s",
			f.Tests, plural(f.Tests, "file", "files"), f.Edits, plural(f.Edits, "file", "files"))
		if f.Outside > 0 {
			detail += fmt.Sprintf("\n\n%d %s outside this PR. Run %s to check existing behavior.", f.Outside,
				plural(f.Outside, "test file is", "test files are"), plural(f.Outside, "it", "them"))
		}
		detail += "\n\nArgus followed file references and didn’t run tests."
	}
	if label == "" {
		return ""
	}
	return localTestCommand(label, detail, base, head, flags, room)
}

func localTestCommand(label, detail, base, head, flags string, room int) string {
	body := fmt.Sprintf("\n<details>\n<summary>%s</summary>\n\n%s\n\n"+
		"Run in a clone with both commits and their shared history.\n\n"+
		"```sh\nargus check --base %s --head %s%s\n```\n\n</details>\n", label, detail, base, head, flags)
	if len(body) > room {
		return ""
	}
	return body
}

func (out Outcome) testSection(room int) string {
	if out.Coverage == nil {
		return ""
	}
	hint := out.SuggestedCheck.section(out.Base, out.Head, out.Coverage.Verified, room, "")
	local := out.TestFocus.section(out.Base, out.Head, out.Coverage.Verified, room-len(hint), out.Coverage.localGaps())
	if hint != "" && local == "" && !out.Coverage.localGaps() {
		local = localTestCommand("Find the edit locally", "Look for **What to test** to see a file and line. The local suggestion can differ from the review.", out.Base, out.Head, " --tests=first", room-len(hint))
	}
	return hint + local
}
