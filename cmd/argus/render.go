package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/localcheck"
	"github.com/anemos-labs/argus/internal/review"
)

const rows = 8

var previewReasons = map[string]string{
	"linked":    "Linked to an edit",
	"lost_test": "Lost a test link",
	"between":   "Between a test and an edit",
	"together":  "Often edited together",
	"text":      "Matching names or words",
}

func count(n int, singular string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %ss", n, singular)
}

func label(r localcheck.Report) string {
	if w := r.Workspace; w != nil {
		target := "tracked edits"
		if w.Target == localcheck.Index {
			target = "staged changes"
		}
		switch r.Scope {
		case localcheck.Scan:
			if r.Comparison != nil {
				return "Branch scan · " + r.MergeBase[:8] + " → branch with " + target
			}
			return "Repository with " + target
		case localcheck.Base:
			return "Branch with " + target + " · since " + r.MergeBase[:8]
		}
	}
	switch r.Scope {
	case localcheck.Scan:
		if r.Comparison != nil {
			return "Branch scan · " + r.MergeBase[:8] + " → " + r.Head[:8]
		}
		return "Repository at " + r.Head[:8]
	case localcheck.Base:
		return "Branch commits · " + r.MergeBase[:8] + " → " + r.Head[:8]
	case localcheck.FollowUp:
		return fmt.Sprintf("Fix plan  ·  %s #%d  ·  since %.8s", r.FollowUp.Repo, r.FollowUp.Number, r.FollowUp.Head)
	case localcheck.Staged:
		return "Staged changes"
	case localcheck.Unstaged:
		return "Unstaged changes"
	default:
		return "Tracked edits"
	}
}

func workspaceSummary(b *strings.Builder, r localcheck.Report) {
	w := r.Workspace
	if w == nil {
		return
	}
	if w.Unavailable {
		b.WriteString("Could not separate the edits. Check the staging area in Git.\n")
		return
	}
	var counts []string
	if r.MergeBase != "" {
		counts = append(counts, fmt.Sprintf("%d committed", w.Committed))
	}
	counts = append(counts, fmt.Sprintf("%d staged", w.Staged))
	if w.Target == localcheck.Worktree {
		counts = append(counts, fmt.Sprintf("%d unstaged", w.Unstaged))
	}
	fmt.Fprintf(b, "Files  ·  %s\n", strings.Join(counts, "  ·  "))
	if w.Split == 0 && w.Restored == 0 {
		return
	}
	if w.Split > 0 {
		fmt.Fprintf(b, "Staged and edited again  ·  %s. Preview the next commit with argus check --staged.\n", count(w.Split, "file"))
	}
	if w.Restored > 0 {
		fmt.Fprintf(b, "Back to the starting version  ·  %s outside the final diff.\n", count(w.Restored, "file"))
	}
	n := 0
	for _, file := range w.Files {
		if n == rows {
			break
		}
		if !file.Restored && !(file.Staged && file.Unstaged) {
			continue
		}
		var steps []string
		if file.Committed {
			steps = append(steps, "Committed")
		}
		if file.Staged {
			steps = append(steps, "Staged")
		}
		if file.Unstaged {
			steps = append(steps, "Unstaged")
		}
		if file.Restored {
			steps = append(steps, "No net change")
		}
		fmt.Fprintf(b, "  %s  ·  %s\n", file.Path, strings.Join(steps, " → "))
		n++
	}
}

func describe(o review.ReviewOmission) string {
	switch o.Reason {
	case "withheld":
		switch o.Cause {
		case "format":
			return "A value matches a credential format. Argus skips this file."
		case "assignment":
			return "A field appears to set a password or token. Argus skips this file."
		case "boundary":
			return "Argus cannot tell where a private value ends. It skips this file."
		case "private_path":
			return "A privacy rule matched. Argus cannot review just part of a file at this path."
		case "file_type":
			return "A privacy rule matched. Argus cannot review just part of this file type."
		case "example":
			return "Argus can only hide whole code examples in new Markdown files. It skips this file."
		case "additional_match":
			return "Other text still matches a privacy rule after the flagged lines are hidden. Argus skips this file."
		case "removed":
			return "A removed line may contain a credential. Argus skips this file."
		}
		return "Withheld by the privacy filter. Inspect the change before sharing it."
	case "redacted":
		switch o.Cause {
		case "blocks":
			return "Argus hides a whole declaration or code example starting here. It can review other edits."
		case "tail":
			return "Argus cannot tell where a private value ends. It stops before this line."
		case "rows":
			return "Argus hides lines that appear to set passwords or tokens. It can review the visible edits."
		}
		return "Possible credential. Argus can review the visible edits."
	case "binary":
		switch o.Cause {
		case "image":
			return "Looks like an image. Compare dimensions, cropping and color in a preview."
		case "pdf":
			return "Looks like a PDF. Compare the page count and layout in a preview."
		case "finder":
			return "This looks like macOS folder settings. Argus skips the binary contents."
		case "thumbnails":
			return "This looks like a Windows thumbnail cache. Argus skips the binary contents."
		}
		return "Binary or invalid text. Argus skips the contents."
	case "size":
		return "The file or combined change exceeded the byte limit."
	case "lines":
		return "The change exceeded the review line limit."
	case "wide":
		return "One required line is too long to review in full."
	case "missing":
		return "Git listed this file but could not return its contents. Fetch the revision and try again."
	case "unsupported":
		return "Unsupported file type. Check for a symbolic link."
	case "diff":
		return "The Git diff exceeded the review limit."
	default:
		return "Argus could not include the full change."
	}
}

func gapSummary(c *review.ChangePreview) string {
	if c == nil {
		return ""
	}
	if c.FileListIncomplete {
		return "Git could not list every changed path. A live review cannot start."
	}
	if c.Binary+c.Excluded == 0 && c.InventoryComplete {
		return ""
	}
	available := c.Paths - c.Binary - c.Excluded
	if c.ParallelPasses > 0 && c.Redacted > 0 && c.Redacted <= c.Excluded && available >= 0 {
		return fmt.Sprintf("Argus can review %s in full and %s in part.", count(available, "file"), count(c.Redacted, "file"))
	}
	if available <= 0 || c.ParallelPasses == 0 {
		return "No files could be prepared for AI review."
	}
	return fmt.Sprintf("Argus can review %d of %d changed files.", available, c.Paths)
}

func previewGaps(b *strings.Builder, c *review.ChangePreview) bool {
	if summary := gapSummary(c); summary != "" {
		b.WriteString("\nReview gaps\n")
		fmt.Fprintf(b, "  %s\n", summary)
		for _, o := range c.Omissions[:min(rows, len(c.Omissions))] {
			at := o.Path
			if o.Line > 0 {
				at += fmt.Sprintf(":%d", o.Line)
			}
			fmt.Fprintf(b, "  %s  ·  %s\n", at, describe(o))
		}
		more(b, len(c.Omissions))
		return true
	}
	return false
}

func preview(b *strings.Builder, r localcheck.Report) {
	c := r.Review
	if c == nil {
		return
	}
	previewGaps(b, c)
	if len(c.Requirements) > 0 {
		b.WriteString("\nDependency and build changes  ·  One example per category\n")
		for _, item := range c.Requirements {
			fmt.Fprintf(b, "  %s  ·  %s\n", item.Path, item.Name)
		}
	}
	if c.ParallelPasses > 0 && r.FollowUp == nil {
		fmt.Fprintf(b, "\nReview estimate  ·  Parallel passes %d  ·  Standard passes %d\n", c.ParallelPasses, c.StandardPasses)
		if c.Trimmed > 0 {
			fmt.Fprintf(b, "  Reduced surrounding text for %s.\n", count(c.Trimmed, "file"))
		}
	}
}

func planProgress(b *strings.Builder, p *localcheck.FollowUpReport) {
	fmt.Fprintf(b, "\nSelected findings (%d)\n", len(p.Findings))
	for _, item := range p.Findings[:min(rows, len(p.Findings))] {
		msg := "Could not verify the original line"
		switch item.Status {
		case "unchanged":
			msg = "Same line"
		case "shifted":
			msg = fmt.Sprintf("Same text now at %s:%d", item.Path, item.Current)
		case "edited":
			msg = "Line edited"
		case "line_removed":
			msg = "Line removed"
		case "path_removed":
			msg = "File removed or renamed"
		}
		fmt.Fprintf(b, "  %s:%d  ·  %s  ·  %s\n", item.Path, item.Line, item.Severity, msg)
	}
	more(b, len(p.Findings))
	b.WriteString("  Check the behavior and run relevant tests. Line changes alone cannot confirm a fix.\n")
}

func more(b *strings.Builder, n int) {
	if n > rows {
		fmt.Fprintf(b, "  + %d more in --json\n", n-rows)
	}
}

func contextPreview(b *strings.Builder, c *review.ChangePreview) {
	if g := c.Groups; g != nil {
		if len(g.Passes) > 1 {
			fmt.Fprintf(b, "\nParallel review groups  ·  %s within passes  ·  %d across passes\n", count(len(g.Links)-g.Across, "direct link"), g.Across)
			b.WriteString("  Compare linked edits together in --html. Links cover files assigned to one pass each.\n")
			if g.Limited {
				b.WriteString("  The map or link sample is incomplete.\n")
			}
		}
		skipped := 0
		for i, pass := range g.Passes {
			if pass.NoExcerpts == "" && !pass.OtherFilesOnly {
				continue
			}
			skipped++
			if skipped > rows {
				continue
			}
			if pass.OtherFilesOnly {
				fmt.Fprintf(b, "  Pass %d  ·  %s  ·  Supporting code can come from other files only.\n", i+1, count(len(pass.Changes), "file"))
				continue
			}
			why := "The diff uses the available space"
			if pass.NoExcerpts == "screened" {
				why = "Privacy screening reduced surrounding text"
			}
			fmt.Fprintf(b, "  Pass %d  ·  %s  ·  %s. No optional excerpts.\n", i+1, count(len(pass.Changes), "file"), why)
		}
		more(b, skipped)
	}
	p := c.Context
	if p == nil {
		return
	}
	if p.Unavailable {
		b.WriteString("\nContext preview unavailable. The pass estimate still applies.\n")
		return
	}
	labels := map[string]string{"changed": "Edited code", "source": "Related code", "test": "Test", "caller": "Caller", "docs": "Documentation", "guidance": "Guidance"}
	search := count(p.Searchable, "searchable file")
	if p.SearchSkipped {
		search = "No excerpt search for these passes"
	}
	fmt.Fprintf(b, "\nContext preview  ·  Parallel passes %d/%d  ·  %s\n", len(p.Passes), c.ParallelPasses, search)
	if p.OnDemand > 0 {
		fmt.Fprintf(b, "  Search includes %s available on demand from Git.\n", count(p.OnDemand, "file"))
	}
	if p.PartlySearchable > 0 {
		fmt.Fprintf(b, "  Argus hid potentially sensitive lines in %s outside the changes.\n", count(p.PartlySearchable, "file"))
	}
	if p.Oversized > 0 {
		fmt.Fprintf(b, "  Related code search skipped %s over 8 MiB.\n", count(p.Oversized, "file"))
	}
	if p.MissingObjects > 0 {
		fmt.Fprintf(b, "  Git could not supply %s for related code search.\n", count(p.MissingObjects, "file"))
	}
	if f := p.Files; f != nil {
		if f.Outside() > 0 {
			fmt.Fprintf(b, "  %s outside your edits  ·  Code %d  ·  Tests %d  ·  Docs and guides %d\n",
				count(f.Outside(), "file"), f.Source, f.Tests, f.Docs)
		} else if f.Edited > 0 {
			fmt.Fprintf(b, "  Extra lines only from %s in this sample.\n", count(f.Edited, "edited file"))
		}
		if f.LinkedEdits > 0 {
			fmt.Fprintf(b, "  Changes from %s shared across passes.\n", count(f.LinkedEdits, "file"))
		}
	}
	n := 0
	limited := p.Limited
	for _, pass := range p.Passes {
		limited = limited || pass.Limited
		for _, excerpt := range pass.Excerpts {
			n++
			if n > rows {
				continue
			}
			where := fmt.Sprintf("%s:%d", excerpt.Path, excerpt.Start)
			if excerpt.End > excerpt.Start {
				where += fmt.Sprintf("-%d", excerpt.End)
			}
			prefix := ""
			if len(p.Passes) > 1 {
				prefix = fmt.Sprintf("Pass %d  ·  ", pass.Number)
			}
			if excerpt.RelatedTo != "" {
				where += fmt.Sprintf("  ·  Edit at line %d linked to %s", excerpt.ChangedLine, excerpt.RelatedTo)
			} else if len(excerpt.TestRoute) > 1 {
				where += " → " + strings.Join(excerpt.TestRoute[1:], " → ")
			} else if hint := previewReasons[excerpt.Reason]; hint != "" {
				where += "  ·  " + hint
			}
			fmt.Fprintf(b, "  %s%-13s  %s\n", prefix, labels[excerpt.Kind], where)
		}
	}
	more(b, n)
	if n == 0 {
		b.WriteString("  No optional excerpts selected for this sample.\n")
	}
	if limited {
		b.WriteString("  Map, search or excerpt limits affected this sample.\n")
	}
	b.WriteString("  Local selection only. Project settings and model requests can change it.\n")
	next := 0
	for _, pass := range p.Passes {
		for _, place := range pass.Suggestions {
			if next == 0 {
				b.WriteString("\nMore places to inspect  ·  Outside the sample for each pass\n")
			}
			next++
			if next > rows {
				continue
			}
			fmt.Fprintf(b, "  Pass %d  ·  %-13s  %s:%d\n", pass.Number, labels[place.Kind], place.Path, place.Line)
		}
	}
	more(b, next)
}

func impacts(b *strings.Builder, title string, items []localcheck.Impact, full bool) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s (%d)\n", title, len(items))
	shown := len(items)
	if !full {
		shown = min(rows, shown)
	}
	for _, item := range items[:shown] {
		where := ""
		if item.Previous {
			where = "  ·  previous revision"
		}
		fmt.Fprintf(b, "  %s%s\n", strings.Join(item.Route, " → "), where)
	}
	if !full {
		more(b, len(items))
	}
}

func recentChanges(b *strings.Builder, p *codemap.ChangePatterns, scan bool) {
	if p == nil || len(p.Together) == 0 && (!scan || len(p.Often) == 0) {
		return
	}
	fmt.Fprintf(b, "\nChange history  ·  %s compared", count(p.Compared, "recent commit"))
	if p.Broad != 0 {
		fmt.Fprintf(b, "  ·  %s skipped", count(p.Broad, "broad change"))
	}
	b.WriteString("\n")
	if scan && len(p.Often) > 0 {
		b.WriteString("  Frequently edited\n")
		for _, f := range p.Often[:min(5, len(p.Often))] {
			fmt.Fprintf(b, "    %s  ·  %s\n", f.Path, count(f.Edits, "edit"))
		}
	}
	if len(p.Together) > 0 {
		b.WriteString("  Often changed together\n")
		for _, row := range p.Together[:min(5, len(p.Together))] {
			action := "Inspect"
			if row.Other.Test {
				action = "Consider running"
			}
			fmt.Fprintf(b, "    %s %s  ·  changed in %d of %d edits to %s\n", action, row.Other.Path, row.Shared, row.File.Edits, row.File.Path)
		}
		b.WriteString("  Past edits are clues. Check the current behavior and test coverage.\n")
	}
	if len(p.Often) > 5 && scan || len(p.Together) > 5 {
		b.WriteString("  More suggestions in --json.\n")
	}
	if p.Limited {
		b.WriteString("  Only the strongest matches are included.\n")
	}
}

func render(r localcheck.Report) string {
	return renderText(r, summaryTests)
}

func tentativeLinks(b *strings.Builder, m *localcheck.MapStats) {
	if m != nil && m.Tentative > 0 {
		fmt.Fprintf(b, "%s left out because multiple files matched.\n", count(m.Tentative, "possible Go link"))
	}
}

type nextStep struct {
	Title   string `json:"title"`
	Command string `json:"command"`
}

// Only fixed examples, never a command assembled from the user's input.
func emptyStep(r localcheck.Report) *nextStep {
	if r.Gaps || r.Review != nil || r.Workspace != nil && (r.Workspace.Restored > 0 || r.Workspace.Unavailable) {
		return nil
	}
	switch r.Scope {
	case localcheck.Staged:
		return &nextStep{"See edits you haven't staged", "argus check --unstaged"}
	case localcheck.Unstaged:
		return &nextStep{"Check what you staged", "argus check --staged"}
	case localcheck.Tracked:
		if r.CanCheckParent {
			return &nextStep{"Review the last commit", "argus check --base HEAD~1"}
		}
		if r.Head != "" {
			return &nextStep{"Explore the current commit", "argus scan"}
		}
	case localcheck.Base:
		if r.Workspace == nil {
			return &nextStep{"See your local edits", "argus check"}
		}
	}
	return nil
}

func renderText(r localcheck.Report, tests testDisplay) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Argus  ·  %s", label(r))
	if r.Review != nil {
		fmt.Fprintf(&b, "  ·  %s", count(r.Review.Paths, "path"))
	} else if r.Scope == localcheck.Scan {
		fmt.Fprintf(&b, "  ·  %s  ·  %s", count(r.Map.Files, "file"), count(r.Map.Tests, "test file"))
	}
	b.WriteByte('\n')
	workspaceSummary(&b, r)
	if r.BaseCommit != "" && r.BaseCommit != r.MergeBase {
		fmt.Fprintf(&b, "\nBase tip %.8s · changes since common ancestor %.8s\n", r.BaseCommit, r.MergeBase)
	}
	if r.Filtered > 0 {
		fmt.Fprintf(&b, "\nGit filters apply to %s. Argus kept staged versions. Stage intended edits and use --staged.\n", count(r.Filtered, "path"))
	}
	if r.Scope != localcheck.Scan {
		if r.FollowUp != nil {
			planProgress(&b, r.FollowUp)
		}
		if r.Review == nil {
			b.WriteString("\nNo changes in this comparison.")
			if r.Scope == localcheck.Tracked || r.Scope == localcheck.Staged {
				b.WriteString(" New files appear after staging.")
			}
			b.WriteByte('\n')
			if next := emptyStep(r); next != nil {
				fmt.Fprintf(&b, "%s with %s\n", next.Title, next.Command)
			}
			return b.String()
		}
		if tests != summaryTests {
			gapsShown := tests == firstTests && previewGaps(&b, r.Review)
			if r.Gaps && !gapsShown {
				b.WriteString("\nReview evidence is incomplete. Run the same check without --tests to inspect the gaps.\n")
			}
			measurements(&b, r.Coverage, false)
			testExecutions(&b, r.Coverage, false, tests == allTests)
			testOrder(&b, r, tests)
			tentativeLinks(&b, r.Map)
			return b.String()
		}
		preview(&b, r)
	} else {
		if tests != summaryTests {
			measurementTotals(&b, r.Coverage, true)
			testExecutions(&b, r.Coverage, true, true)
			testPriorities(&b, r, true)
			tentativeLinks(&b, r.Map)
			return b.String()
		}
		testPriorities(&b, r, false)
	}
	checks := r.Checks
	if r.Comparison != nil {
		checks = branchChecks(&b, r)
	}
	measurements(&b, r.Coverage, r.Scope == localcheck.Scan)
	testExecutions(&b, r.Coverage, r.Scope == localcheck.Scan, false)
	if len(checks) > 0 {
		fmt.Fprintf(&b, "\nWhat to check (%d)\n", len(checks))
		for _, c := range checks[:min(rows, len(checks))] {
			const limit = 5
			if c.Status == "new" {
				b.WriteString("  Newly seen ·")
			} else if c.Status == "changed" {
				b.WriteString("  Changed group ·")
			}
			fmt.Fprintf(&b, "  %s", c.Path)
			if len(c.Related) > 0 {
				sep := " → "
				if c.Kind == "identical_files" {
					sep = " = "
				}
				b.WriteString(sep + strings.Join(c.Related[:min(limit, len(c.Related))], sep))
				if len(c.Related) > limit {
					fmt.Fprintf(&b, " … +%d", len(c.Related)-limit)
				}
			}
			if len(c.Members) > len(c.Related) {
				fmt.Fprintf(&b, "  ·  Example loop in a group of %d files", len(c.Members))
			}
			fmt.Fprintf(&b, "\n    %s\n", c.Message)
		}
		more(&b, len(checks))
	} else if r.Comparison != nil {
		b.WriteString("\nNo new or changed maintenance groups were seen.\n")
	} else if r.Scope == localcheck.Scan {
		b.WriteString("\nNo import loops, identical files or shared files far from tests were found in the map.\n")
	}
	if r.Scope == localcheck.Scan {
		files := slices.Clone(r.Files)
		slices.SortFunc(files, func(a, b codemap.ScanFile) int {
			return cmp.Or(cmp.Compare(b.Consumers, a.Consumers), strings.Compare(a.Path, b.Path))
		})
		n := 0
		for _, f := range files {
			if f.Test || f.Consumers == 0 {
				continue
			}
			if n == 0 {
				b.WriteString("\nMost shared files\n")
			}
			fmt.Fprintf(&b, "  %s  ·  %s\n", f.Path, count(f.Consumers, "direct caller"))
			n++
			if n == 5 {
				break
			}
		}
	} else {
		testOrder(&b, r, summaryTests)
		callerLabel := "Callers to inspect"
		if r.FollowUp != nil {
			callerLabel = "Callers near the findings"
		}
		impacts(&b, callerLabel, r.Callers, false)
	}
	recentChanges(&b, r.Patterns, r.Scope == localcheck.Scan)
	if r.Review != nil {
		contextPreview(&b, r.Review)
	}
	m := r.Map
	fmt.Fprintf(&b, "\nStatic map  ·  %s  ·  %s", count(m.Files, "file"), count(m.Links, "link"))
	if m.Skipped+m.Excluded > 0 {
		fmt.Fprintf(&b, "  ·  %d skipped or excluded", m.Skipped+m.Excluded)
	}
	if m.Unresolved > 0 {
		fmt.Fprintf(&b, "  ·  %d unresolved imports", m.Unresolved)
	}
	b.WriteString("\n")
	tentativeLinks(&b, m)
	if r.Comparison == nil && (m.Partial || m.PreviousPartial || m.ImportLimit) {
		b.WriteString("Some mapping was incomplete. Check unlisted dependencies manually.\n")
	}
	b.WriteString("Local analysis only. No model calls or tests ran. Project rules apply during PR review.\n")
	return b.String()
}
