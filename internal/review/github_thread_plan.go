package review

import (
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
)

// ThreadPlan is the preview of the comment, review and individual discussions.
// Publication may omit discussions that already belong to this app on the PR.
type ThreadPlan struct {
	Body       string        `json:"body"`
	ReviewBody string        `json:"reviewBody"`
	Threads    []ThreadDraft `json:"threads"`
	Shown      int           `json:"shown"`
	Withheld   int           `json:"withheld"`
	localPlan  string
}

type ThreadDraft struct {
	Index int    `json:"index"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Body  string `json:"body"`
	Key   string `json:"-"`
}

// Only screened coordinates and titles reach this function. None can contain
// a NUL separator. A new vote, severity or commit preserves the discussion.
func githubDiscussionKey(repo string, number int, f Summary) string {
	id := fmt.Sprintf("argus:discussion:v1\x00%s\x00%d\x00%s\x00%d\x00%s", strings.ToLower(repo), number, f.Path, f.Line, f.Title)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
}

const (
	threadCounts      = "\n**Finding details** · %d shown · %d withheld.\n\n"
	threadIndex       = "\n### Discussions\n\n[Open the diff](https://github.com/%s/pull/%d/files) · %d %s with findings\n\n"
	threadRow         = "- %s%s  \n  [`%s:%d`](%s) · %s\n"
	threadMore        = "\n<details>\n<summary>More discussions</summary>\n\n"
	threadEnd         = "\n</details>\n"
	threadFooter      = "\n<details>\n<summary>How to close a finding</summary>\n\nChoose **Reply** on the finding. " + discussionInstructions + " Use **Resolve conversation**. GitHub may mark a reused thread as outdated after a push.\n\n</details>\n"
	threadLink        = "[Discuss L%d](%s)"
	threadUnconfirmed = "Delivery unconfirmed"
	threadIncomplete  = "\n> **Inline review incomplete.** GitHub confirmed %d of %d discussions. Check the review before retrying.\n"
)

// GitHubThreadPlan uses the same screening and ordering as the flat preview.
// Budget the index before approving any inline writes. A confirmed link can
// be longer than its placeholder, and partial delivery adds a warning.
func GitHubThreadPlan(repo string, number int, out Outcome) (plan ThreadPlan, err error) {
	var b, footer strings.Builder
	if err := githubReportLayout(&b, &footer, repo, number, out); err != nil {
		return ThreadPlan{}, err
	}
	plan.Threads = []ThreadDraft{}
	// The total finding count bounds every displayed count, including the
	// number of issues in a file and the number of confirmed discussions.
	n := len(out.Findings)
	remaining := githubReportLimit - b.Len() - footer.Len() - len(fmt.Sprintf(threadCounts, n, n)) -
		len(fmt.Sprintf(threadIndex, repo, number, n, "files")) - len(threadMore) - len(threadEnd) - len(threadFooter) - len(fmt.Sprintf(threadIncomplete, n, n))
	longestURL := fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r%d", repo, number, int64(math.MaxInt64))
	files := map[string]bool{}
	seen := make(map[string]bool)
	for _, row := range githubReportRows(repo, out, b.Len()+footer.Len()) {
		f := out.Findings[row.index]
		key := githubDiscussionKey(repo, number, f)
		if seen[key] {
			continue
		}
		seen[key] = true
		link := Link(repo, out.Head, Cite{File: f.Path, Line: f.Line})
		placeholder := discussionPlaceholder(row.index, f.Line)
		size := len(fmt.Sprintf(threadRow, severity(f.Severity), "", f.Path, f.Line, link, "")) +
			max(len(placeholder), len(threadUnconfirmed), len(fmt.Sprintf(threadLink, f.Line, longestURL)))
		if size > remaining {
			continue
		}
		remaining -= size
		body := fmt.Sprintf("<!-- argus:discussion:v1:%s -->\n**%s · %s**\n\n[`%s:%d`](%s) · %d independent confirmations", key, severity(f.Severity), markdown(f.Title, 480), f.Path, f.Line, link, f.Confirms)
		plan.Threads = append(plan.Threads, ThreadDraft{Index: row.index, Path: f.Path, Line: f.Line, Body: body + "\n\n" + discussionInstructions, Key: key})
		files[f.Path] = true
	}
	plan.Shown = len(plan.Threads)
	plan.Withheld = len(out.Findings) - plan.Shown
	if plan.Withheld > 0 {
		fmt.Fprintf(&b, threadCounts, plan.Shown, plan.Withheld)
	}
	if len(files) > 0 {
		fmt.Fprintf(&b, threadIndex, repo, number, len(files), plural(len(files), "file", "files"))
		// Budget full discussion URLs before allowing optional title text.
		// A long title must never displace another eligible discussion.
		for i, d := range plan.Threads {
			if i == maxWalkthroughFindings {
				b.WriteString(threadMore)
			}
			f := out.Findings[d.Index]
			link := Link(repo, out.Head, Cite{File: f.Path, Line: f.Line})
			label := " · **" + markdown(f.Title, 480) + "**"
			if len(label) > remaining {
				label = ""
			}
			remaining -= len(label)
			fmt.Fprintf(&b, threadRow, severity(f.Severity), label, f.Path, f.Line, link, discussionPlaceholder(d.Index, d.Line))
		}
		if len(plan.Threads) > maxWalkthroughFindings {
			b.WriteString(threadEnd)
		}
		b.WriteString(threadFooter)
	}
	if len(files) > 0 {
		status := "Completed review"
		if out.Status == "partial" {
			status = "Partial review"
		} else {
			locations := make([]PlanItem, 0, len(plan.Threads))
			for _, d := range plan.Threads {
				locations = append(locations, locationItem(d.Path, d.Line, out.Findings[d.Index].Severity))
			}
			// Remaining already reserves every final URL and delivery warning.
			plan.localPlan = planSection(repo, number, out.Head, locations, remaining)
		}
		plan.ReviewBody = fmt.Sprintf("**Argus · %s** at [`%s`](https://github.com/%s/commit/%s). Discuss each finding in its inline thread.", status, out.Head[:12], repo, out.Head)
	}
	b.WriteString(out.testSection(remaining - len(plan.localPlan)))
	b.WriteString(footer.String())
	b.WriteString(plan.localPlan)
	if b.Len() > githubReportLimit {
		return ThreadPlan{}, errGitHubReport
	}
	plan.Body = b.String()
	return plan, nil
}

// A GitHub root ID does not exist until GitHub accepts the review.
// Substitute only this generated label, never reviewer-provided Markdown.
func discussionPlaceholder(index, line int) string {
	return fmt.Sprintf("Discuss L%d<!-- argus:link:%d -->", line, index)
}

func (plan ThreadPlan) linkedBody(confirmed map[int]string) string {
	substitutions := make([]string, 0, 2*len(plan.Threads))
	for _, d := range plan.Threads {
		value := threadUnconfirmed
		if u := confirmed[d.Index]; u != "" {
			value = fmt.Sprintf(threadLink, d.Line, u)
		}
		substitutions = append(substitutions, discussionPlaceholder(d.Index, d.Line), value)
	}
	body := strings.NewReplacer(substitutions...).Replace(plan.Body)
	if len(confirmed) < len(plan.Threads) {
		// A missing discussion also removes its line number from the index.
		body = strings.TrimSuffix(body, plan.localPlan)
		body += fmt.Sprintf(threadIncomplete, len(confirmed), len(plan.Threads))
	}
	return body
}
