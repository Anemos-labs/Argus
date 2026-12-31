package review

// GitHub can show the step that failed without publishing a path,
// provider message, omitted text, or a claim about the rest of the PR.
// Omissions are a bounded sample. Never infer totals from this list.
func (c *ReviewCoverage) gapAction() string {
	if c == nil || c.Verified < 0 || c.Verified >= c.Paths {
		return ""
	}
	switch {
	case c.previewOnly():
		return "Check the previews in Files changed. A retry skips the same content."
	case c.desktopOnly():
		return "Check whether these files belong in this PR."
	case c.Withheld > 0 || c.Redacted > 0:
		return "Check the hidden changes locally. A retry uses the same privacy filter."
	case c.OverLimit > 0:
		for _, v := range c.Omissions {
			if v.Reason == "wide" {
				return "A single line was too long. Check it locally or split that line before trying again."
			}
		}
		return "Inspect the oversized changes locally. A retry uses the same size limits."
	case c.Unsupported > 0:
		return "Inspect the unsupported files locally, including the target of any changed link."
	case c.Binary > 0:
		return "Open the skipped files in their original format and compare them with the previous version."
	case c.Missing > 0:
		return "A fresh review can try fetching the missing code again."
	case c.Stop == reviewTimeLimit:
		return "A new review starts over. Check the remaining changes or allow more review time."
	case c.FinalFailures > 0 && c.FinalFailures <= c.Rejected:
		return "Run a new review to retry verification."
	}
	for _, item := range c.Omissions {
		if item.Reason != "unverified" {
			continue
		}
		switch item.Cause {
		case "line":
			return "Argus couldn’t verify a cited line. Compare the remaining changes with the reviewed commit."
		case "outside_edit":
			return "Argus read the change, but a reviewer cited a line outside the reviewed edits. Check the remaining changes."
		case "blank_quote":
			return "Argus read the change, but a reviewer cited a blank line. Check the remaining changes."
		case "long_quote":
			return "Argus read the change, but a reviewer cited a line too long to quote. Check the remaining changes."
		case "wrong_path":
			return "The final reviewer named a different file. A new review can try again."
		case "lead":
			return "The final reviewer left a file unchecked. Inspect the remaining changes."
		case "panel", "readers":
			return "Too few independent reviewers checked a file. A new review can try again."
		case "final":
			return "The final check stopped after reviewers answered. A new review can retry verification."
		case "review":
			return "The review stopped while waiting for independent answers. A new review can try again."
		case "search":
			return "The review stopped while looking for related code. A new review can try again."
		}
	}
	return ""
}

// The ordinary walkthrough has room to explain how to handle a gap.
// Leave short check summaries and restricted publication rules intact.
func (o Outcome) walkthroughNotice() string {
	notice := o.coverageNotice()
	if !o.Restricted {
		if action := o.Coverage.gapAction(); action != "" {
			return notice + " " + action
		}
	}
	return notice
}
