package review

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/github"
)

const (
	githubReportMarker = "<!-- argus:pr-report:v1 -->"
	githubReportLimit  = 60000
)

var errGitHubReport = errors.New("A saved review and exact pull request revisions are required.")

// Public reports have a smaller disclosure surface than the private walkthrough.
// Only the title and exact coordinate of each retained finding can leave Argus.
// Decline ambiguous fields as a unit instead of rewriting a path or showing
// what might be a misleading fragment of a title.
var reportPrivateText = regexp.MustCompile(`(?i)(?:\b(?:bearer|basic|token|secret|password|passwd|api[_ -]?key)\s*[:=]|[a-z0-9_-]{32,}|\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|\b[a-z][a-z0-9+.-]*://|www\.|//|\b(?:javascript|mailto|data):)`)

func reportFieldOK(s string) bool {
	return s != "" && s != "Sensitive text omitted" && utf8.ValidString(s) &&
		strings.TrimSpace(s) == s && strings.IndexFunc(s, unsafeRune) < 0 &&
		!strings.ContainsAny(s, "@<`|\\") && !sensitive.MatchString(s) && !reportPrivateText.MatchString(s)
}

func githubReportRow(repo, head string, f Summary) string {
	// Legacy summaries have no clipping flag. A shortened field can end
	// up to three bytes before its byte limit at a UTF-8 boundary.
	if len(f.Path) > 320-utf8.UTFMax || len(f.Title) > 240-utf8.UTFMax || f.Confirms < 2 || f.Confirms > 256 ||
		!reportFieldOK(f.Title) || !reportFieldOK(f.Path) || strings.ContainsAny(f.Path, ">[]") ||
		strings.ContainsAny(f.Title, "{};") || strings.Contains(f.Title, "](") {
		return ""
	}
	if _, ok := sevOrder[f.Severity]; !ok {
		return ""
	}
	link := Link(repo, head, Cite{File: f.Path, Line: f.Line})
	if link == "" {
		return ""
	}
	return fmt.Sprintf("- **%s** · [%s](%s)  \n  `%s:%d` · %d confirmations\n", severity(f.Severity), markdown(f.Title, 480), link, f.Path, f.Line, f.Confirms)
}

// GitHubReportBody renders only a saved outcome. The caller revalidates the
// installation, repository and both revisions before publishing that preview.
func GitHubReportBody(repo string, number int, out Outcome, mode string) (body string, shown, withheld int, err error) {
	if mode != "findings" && mode != "summary" {
		return "", 0, 0, errGitHubReport
	}
	var b, footer strings.Builder
	if err := githubReportLayout(&b, &footer, repo, number, out); err != nil {
		return "", 0, 0, err
	}
	var locations []PlanItem
	if mode == "findings" {
		for _, item := range githubReportRows(repo, out, b.Len()+footer.Len()) {
			if shown == 0 {
				b.WriteString(githubReportHeading)
			}
			if shown == maxWalkthroughFindings {
				b.WriteString("\n<details>\n<summary>More findings</summary>\n\n")
			}
			b.WriteString(item.row)
			f := out.Findings[item.index]
			locations = append(locations, locationItem(f.Path, f.Line, f.Severity))
			shown++
		}
	}
	if shown > maxWalkthroughFindings {
		b.WriteString("\n</details>\n")
	}
	withheld = len(out.Findings) - shown
	if mode == "summary" && withheld > 0 {
		b.WriteString("**Summary only.** This update omits file locations and finding titles. Previously published discussions are unchanged.\n")
	}
	if withheld > 0 {
		fmt.Fprintf(&b, "\n**Finding details** · %d shown · %d withheld.\n", shown, withheld)
	}
	room := githubReportLimit - b.Len() - footer.Len()
	var plan string
	if out.Status == "completed" && shown > 0 {
		plan = planSection(repo, number, out.Head, locations, room)
	}
	b.WriteString(out.testSection(room - len(plan)))
	b.WriteString(footer.String())
	b.WriteString(plan)
	return b.String(), shown, withheld, nil
}

// Publish only counts. The saved map examples can include files outside
// the PR. A lost static path cannot establish a defect or a coverage drop.
func (out Outcome) testLinkNotice() string {
	loss := out.LostTests
	if loss == nil || loss.Files <= 0 || loss.Outside < 0 || loss.Outside > loss.Files {
		return ""
	}
	outside := ""
	if loss.Outside > 0 {
		outside = fmt.Sprintf(" (%d outside the diff)", loss.Outside)
	}
	return fmt.Sprintf("Argus can no longer trace a test to %d %s%s. Actual coverage may be unchanged.", loss.Files, plural(loss.Files, "file", "files"), outside)
}

func githubReportLayout(b, footer *strings.Builder, repo string, number int, out Outcome) error {
	if !github.ValidRepo(repo) || number < 1 ||
		(out.Status != "partial" && out.Status != "completed") ||
		!objectID.MatchString(out.Head) || !objectID.MatchString(out.Base) ||
		strings.Trim(out.Head, "0") == "" || strings.Trim(out.Base, "0") == "" ||
		len(out.Findings) > MaxFindingSummaries {
		return errGitHubReport
	}
	write := func(format string, args ...any) { fmt.Fprintf(b, format, args...) }
	n := len(out.Findings)
	status := "Completed review"
	switch {
	case out.Status == "partial":
		status = "Partial review"
	case n > 0:
		status = fmt.Sprintf("%d confirmed %s", n, plural(n, "finding", "findings"))
	case out.UnsavedFindings == 0 && out.Coverage != nil && out.Coverage.Paths > 0 && out.Coverage.Paths == out.Coverage.Verified:
		status = "No confirmed findings"
	}
	write("%s\n## Argus · %s\n\n", githubReportMarker, status)
	write("[`%s`](https://github.com/%s/commit/%s) · [Reviewed changes](https://github.com/%s/compare/%s...%s)", out.Head[:8], repo, out.Head, repo, out.Base, out.Head)
	var compared string
	if u := out.SinceReview; out.Status == "completed" && out.SummaryComplete && out.Restricted && u.validFor(out.Head) {
		compared = out.locations.markdown(n)
		if compared != "" {
			write(" · [Since the last review](https://github.com/%s/compare/%s..%s)", repo, u.From, out.Head)
		}
	}
	if n > 0 {
		var counts [5]int
		for _, f := range out.Findings {
			i, ok := sevOrder[f.Severity]
			if !ok {
				i = 4
			}
			counts[i]++
		}
		if out.Status == "partial" {
			write(" · **%d confirmed %s**", n, plural(n, "finding", "findings"))
		}
		for i, label := range []string{"critical", "high", "medium", "low", "unrated"} {
			if counts[i] > 0 {
				write(" · %d %s", counts[i], label)
			}
		}
	}
	write("\n\n")
	b.WriteString(compared)
	var details, gaps strings.Builder
	detail := func(format string, args ...any) { fmt.Fprintf(&details, format, args...) }
	gap := func(format string, args ...any) { fmt.Fprintf(&gaps, format, args...) }
	label := "Review details"
	if c := out.Coverage; c != nil {
		if c.Verified < 0 || c.Paths < c.Verified || c.Fixtures < 0 || c.Paths+c.Fixtures < c.Paths || c.Excluded < 0 || c.Binary < 0 || c.DesktopFiles < 0 || c.DesktopFiles > c.Binary ||
			c.PreviewFiles < 0 || c.PreviewFiles > c.Binary-c.DesktopFiles ||
			c.OverLimit < 0 || c.Unsupported < 0 || c.OverLimit > c.Excluded-c.Unsupported ||
			c.Withheld < 0 || c.Redacted < 0 || c.Withheld > c.Excluded-c.Unsupported-c.OverLimit ||
			c.Redacted > c.Excluded-c.Unsupported-c.OverLimit-c.Withheld || c.Redacted > c.Paths-c.Verified ||
			c.Missing < 0 || c.Missing > c.Excluded-c.Unsupported-c.OverLimit-c.Withheld-c.Redacted || c.Missing > c.Paths-c.Verified-c.Redacted ||
			c.ReviewedInPart < 0 || c.ReviewedInPart > c.Redacted ||
			c.ContextTrimmed < 0 || c.ContextTrimmed > c.Paths {
			return errGitHubReport
		}
		scope := "changed"
		if c.Fixtures > 0 {
			scope = "in-scope"
		}
		coverage := fmt.Sprintf("%d of %d %s %s verified", c.Verified, c.Paths, scope, plural(c.Paths, "path", "paths"))
		if c.knownBinaries() {
			gap("**%s**.\n", coverage)
		} else if missing := c.Paths - c.Verified; missing > 0 {
			gap("**%s** · %d unverified %s.\n", coverage, missing, plural(missing, "path", "paths"))
		} else {
			label = coverage
		}
		if out.Status == "partial" && c.Stop == reviewTimeLimit {
			gap("Time limit reached. Only verified results are included.\n")
		}
		if c.Fixtures > 0 {
			detail("- %d total changed paths · **%d** fixture paths outside model scope\n", c.Paths+c.Fixtures, c.Fixtures)
		}
		// Older runs only recorded dispatches. Never present a
		// started pass as verified or include superseded passes in the total.
		if c.Completed != 0 || c.PartialPasses != 0 || c.Parallel && (c.Ballots != nil || c.Rejected != 0 || c.Repacked != 0) {
			if c.DeletionRetries < 0 || c.DeletionRetries > c.Repacked || c.Planned < c.Repacked || c.Completed < 0 || c.Rejected < 0 ||
				c.FinalFailures < 0 || c.FinalFailures > c.Rejected ||
				c.Completed > c.Planned-c.Repacked || c.Rejected > c.Planned-c.Repacked-c.Completed ||
				c.PartialPasses < 0 || c.PartialPasses > c.Planned-c.Repacked-c.Completed-c.Rejected {
				return errGitHubReport
			}
			if c.PartialPasses > 0 {
				detail("- %s", c.retainedDescription())
			} else {
				detail("- %d of %d %s verified", c.Completed, c.Planned-c.Repacked, plural(c.Planned-c.Repacked, "pass", "passes"))
			}
			if c.DeletionRetries > 0 {
				detail(" · %d deletion %s", c.DeletionRetries, plural(c.DeletionRetries, "retry", "retries"))
			}
			if n := c.Rejected - c.FinalFailures; n > 0 {
				detail(" · %d below the verification threshold", n)
			}
			detail("\n")
		}
		if c.ContextTrimmed > 0 {
			detail("- Optional surrounding lines omitted for **%d** %s. Changed lines and anchors remain required.\n", c.ContextTrimmed, plural(c.ContextTrimmed, "path", "paths"))
		}
		if c.Binary > 0 && !c.knownBinaries() {
			gap("Binary or non-UTF-8 files skipped · **%d**\n", c.Binary)
		}
		if why := c.inputNotice(); why != "" {
			gap("%s", why)
			gap("\n")
		}
		if other := c.Excluded - c.OverLimit - c.Unsupported - c.Withheld - c.Redacted - c.Missing; other > 0 {
			gap("Changes excluded from full review · **%d**\n", other)
		}
	} else {
		gap("Path coverage was not recorded.\n")
	}
	if out.Status == "partial" || gaps.Len() > 0 {
		write("> [!WARNING]\n")
		if gaps.Len() > 0 {
			write("> %s\n", strings.ReplaceAll(strings.TrimSpace(gaps.String()), "\n", "\n> "))
		}
		if action := out.Coverage.gapAction(); action != "" {
			write("> %s\n\n", action)
		} else {
			write("> Check the remaining changes before merging.\n\n")
		}
		if n == 0 && out.UnsavedFindings == 0 && out.Status == "partial" {
			write("No confirmed findings in the verified changes.\n\n")
		}
	}
	if notice := out.testLinkNotice(); notice != "" {
		write("- %s\n", notice)
	}
	if n := out.RemovedTestCount; n > 0 {
		write("- The npm test command dropped references to **%d** deleted test %s. Review the change in test coverage.\n", n, plural(n, "file", "files"))
	}
	if n := len(out.SupplyChain); n > 0 {
		detail("- Dependency and build changes · **%d** %s. Standard review rules apply.\n", n, plural(n, "category", "categories"))
	}
	if n := len(out.PolicyFailures); n > 0 {
		write("- Project rules requiring attention · **%d**\n", n)
	}
	if out.Unresolved > 0 {
		write("- Unconfirmed concerns · **%d**\n", out.Unresolved)
	}
	if out.UnsavedFindings > 0 {
		write("- Additional confirmed findings beyond the saved report limit · **%d**\n", out.UnsavedFindings)
	}
	if s := out.Sources; s != nil && s.Files != nil {
		if extra := extraSources(*s.Files, s.Citations); extra != "" {
			detail("\n%s", extra)
		}
	}
	fmt.Fprintf(footer, "\n<details>\n<summary>%s</summary>\n\n[PR #%d](https://github.com/%s/pull/%d) · [Base `%s`](https://github.com/%s/commit/%s) → [Head `%s`](https://github.com/%s/commit/%s)\n\n", label, number, repo, number, out.Base[:8], repo, out.Base, out.Head[:8], repo, out.Head)
	if details.Len() > 0 {
		fmt.Fprintf(footer, "%s\n\n", strings.TrimSpace(details.String()))
	}
	footer.WriteString("</details>\n")
	return nil
}

const githubReportHeading = "\n### Findings\n\n"

type githubReportItem struct {
	index int
	row   string
}

// The flat and threaded previews share the same disclosure decisions, ordering
// and byte budget. Preserve the index into the saved outcome for publication.
func githubReportRows(repo string, out Outcome, size int) []githubReportItem {
	indices := make([]int, len(out.Findings))
	for i := range indices {
		indices[i] = i
	}
	slices.SortFunc(indices, func(i, j int) int {
		a, b := out.Findings[i], out.Findings[j]
		return cmp.Or(cmp.Compare(sevOrder[a.Severity], sevOrder[b.Severity]), cmp.Compare(a.Path, b.Path),
			cmp.Compare(a.Line, b.Line), cmp.Compare(a.Title, b.Title), cmp.Compare(b.Confirms, a.Confirms), cmp.Compare(i, j))
	})
	var items []githubReportItem
	for _, i := range indices {
		row := githubReportRow(repo, out.Head, out.Findings[i])
		if row == "" || size+len(githubReportHeading)+len(row)+384 > githubReportLimit {
			continue
		}
		if len(items) == 0 {
			size += len(githubReportHeading)
		}
		items = append(items, githubReportItem{index: i, row: row})
		size += len(row)
	}
	return items
}

// Prevent two local publishers from racing a read followed by a create.
var publishingGitHubReports sync.Map

// PublishGitHubReport updates a single app-owned conversation comment.
// Pass only the server-rendered output of GitHubReportBody for this PR.
// An ambiguous write is never followed by a second write. A subsequent
// explicit publication starts from a fresh, complete listing.
func PublishGitHubReport(ctx context.Context, gh *github.Client, repo string, number int, body string) (string, error) {
	unlock, err := reservePublication(gh, repo, number, body)
	if err != nil {
		return "", err
	}
	defer unlock()
	target, err := reportTarget(ctx, gh, repo, number)
	if err != nil {
		return "", err
	}
	return storeReport(ctx, gh, repo, number, body, target)
}

func reservePublication(gh *github.Client, repo string, number int, body string) (func(), error) {
	if gh == nil || !github.ValidRepo(repo) || number < 1 || len(body) > githubReportLimit ||
		!utf8.ValidString(body) || !strings.HasPrefix(body, githubReportMarker+"\n## Argus · ") ||
		strings.Count(body, githubReportMarker) != 1 ||
		!strings.Contains(body, fmt.Sprintf("](https://github.com/%s/pull/%d)", repo, number)) {
		return nil, errGitHubReport
	}
	key := fmt.Sprintf("%s#%d", strings.ToLower(repo), number)
	if _, busy := publishingGitHubReports.LoadOrStore(key, struct{}{}); busy {
		return nil, errors.New("A report is already being published for this pull request.")
	}
	return func() { publishingGitHubReports.Delete(key) }, nil
}

func reportTarget(ctx context.Context, gh *github.Client, repo string, number int) (github.Comment, error) {
	comments, err := gh.Comments(ctx, repo, number)
	if err != nil {
		return github.Comment{}, errors.New("Could not verify existing GitHub reports.")
	}
	var target github.Comment
	for _, c := range comments {
		first, _, _ := strings.Cut(c.Body, "\n")
		if strings.TrimSpace(first) != githubReportMarker {
			continue
		}
		own, err := gh.OwnsComment(ctx, c)
		if err != nil {
			return github.Comment{}, errors.New("Could not verify the GitHub App author.")
		}
		if !own {
			continue
		}
		if target.ID != 0 {
			return github.Comment{}, errors.New("Multiple Argus reports exist on this pull request. No changes were made.")
		}
		target = c
	}
	return target, nil
}

func storeReport(ctx context.Context, gh *github.Client, repo string, number int, body string, target github.Comment) (string, error) {
	if len(body) > githubReportLimit {
		return "", errGitHubReport
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if target.ID == 0 {
		created, err := gh.Comment(ctx, repo, number, body)
		if err != nil {
			return "", errors.New("Could not confirm creation. Check the pull request before publishing again.")
		}
		if created.User != (github.User{}) || created.Via != nil {
			own, err := gh.OwnsComment(ctx, *created)
			if err != nil || !own {
				return "", errors.New("Could not confirm the new report author. Check the pull request before publishing again.")
			}
		}
		target = *created
	} else if target.Body != body {
		if err := gh.EditComment(ctx, repo, target.ID, body); err != nil {
			return "", errors.New("Could not confirm the update. Check the pull request before publishing again.")
		}
	}
	return fmt.Sprintf("https://github.com/%s/pull/%d#issuecomment-%d", repo, number, target.ID), nil
}
