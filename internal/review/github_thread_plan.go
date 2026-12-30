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
	threadCounts = "**Finding details** · %d shown · %d withheld.\n\n"
	threadIndex  = "Open [**Files changed**](https://github.com/%s/pull/%d/files) to see eligible findings inline. Argus reuses existing threads, which GitHub may mark as outdated after a push.\n\n" +
		"Choose **Reply** on each finding. " + discussionInstructions + " Use **Resolve conversation** on the thread.\n\n" +
		"<details>\n<summary>Reviewed files with findings · %d</summary>\n\n" +
		"| File at reviewed head | Highest severity | Findings | Discussion |\n|---|---|---:|---|\n"
	threadRow         = "| [`%s`](%s) | %s | %d | %s |\n"
	threadSeparator   = " · "
	threadFooter      = "\n</details>\n"
	threadLink        = "[Discuss L%d](%s)"
	threadUnconfirmed = "Delivery unconfirmed"
	threadIncomplete  = "\n> **Inline review incomplete.** GitHub confirmed %d of %d discussions. Check the review before retrying.\n"
)

// GitHubThreadPlan uses the same screening and ordering as the flat preview.
// Budget the index before approving any inline writes. A confirmed link can
// be longer than its placeholder, and partial delivery adds a warning.
func GitHubThreadPlan(repo string, number int, out Outcome) (plan ThreadPlan, err error) {
	var b strings.Builder
	if err := githubReportHeader(&b, repo, number, out); err != nil {
		return ThreadPlan{}, err
	}
	plan.Threads = []ThreadDraft{}
	// The total finding count bounds every displayed count, including the
	// number of issues in a file and the number of confirmed discussions.
	n := len(out.Findings)
	remaining := githubReportLimit - b.Len() - len(fmt.Sprintf(threadCounts, n, n)) -
		len(fmt.Sprintf(threadIndex, repo, number, n)) - len(threadFooter) - len(fmt.Sprintf(threadIncomplete, n, n))
	longestURL := fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r%d", repo, number, int64(math.MaxInt64))
	type fileGroup struct {
		path, link, severity string
		links                []string
	}
	var files []*fileGroup
	byPath := make(map[string]*fileGroup)
	seen := make(map[string]bool)
	for _, row := range githubReportRows(repo, out, b.Len()) {
		f := out.Findings[row.index]
		key := githubDiscussionKey(repo, number, f)
		if seen[key] {
			continue
		}
		seen[key] = true
		link := Link(repo, out.Head, Cite{File: f.Path, Line: f.Line})
		placeholder := discussionPlaceholder(row.index, f.Line)
		size := max(len(placeholder), len(threadUnconfirmed), len(fmt.Sprintf(threadLink, f.Line, longestURL)))
		file := byPath[f.Path]
		if file == nil {
			size += len(fmt.Sprintf(threadRow, f.Path, link, severity(f.Severity), n, ""))
		} else {
			size += len(threadSeparator)
		}
		if size > remaining {
			continue
		}
		remaining -= size
		body := fmt.Sprintf("<!-- argus:discussion:v1:%s -->\n**%s · %s**\n\n[`%s:%d`](%s) · %d independent confirmations", key, severity(f.Severity), markdown(f.Title, 480), f.Path, f.Line, link, f.Confirms)
		plan.Threads = append(plan.Threads, ThreadDraft{Index: row.index, Path: f.Path, Line: f.Line, Body: body + "\n\n" + discussionInstructions, Key: key})
		if file == nil {
			file = &fileGroup{path: f.Path, link: link, severity: severity(f.Severity)}
			byPath[f.Path] = file
			files = append(files, file)
		}
		file.links = append(file.links, placeholder)
	}
	plan.Shown = len(plan.Threads)
	plan.Withheld = len(out.Findings) - plan.Shown
	fmt.Fprintf(&b, threadCounts, plan.Shown, plan.Withheld)
	if len(files) > 0 {
		fmt.Fprintf(&b, threadIndex, repo, number, len(files))
		for _, file := range files {
			fmt.Fprintf(&b, threadRow, file.path, file.link, file.severity, len(file.links), strings.Join(file.links, threadSeparator))
		}
		b.WriteString(threadFooter)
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
			b.WriteString(plan.localPlan)
		}
		plan.ReviewBody = fmt.Sprintf("**Argus · %s** at [`%s`](https://github.com/%s/commit/%s). Discuss each finding in its inline thread.", status, out.Head[:12], repo, out.Head)
	}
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
