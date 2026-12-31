package review

import (
	"regexp"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

// This also catches an assignment split at a section boundary, where
// the first byte of the value is absent from the current prompt.
var openAssignment = regexp.MustCompile(`(?im)` + privateField + `[ \t]*(?::=|[:=])[ \t]*$`)

func redactAssignments(parts []changes.Diff) ([]changes.Diff, ReviewOmission) {
	if len(parts) == 0 || len(parts[0].Files) != 1 {
		return nil, ReviewOmission{}
	}
	file := parts[0].Files[0]
	if !briefing.TaskPath(file.Path) {
		return nil, ReviewOmission{Cause: "private_path"}
	}
	if file.Deleted || file.Gitlink {
		return nil, ReviewOmission{}
	}
	if strings.HasSuffix(file.Path, ".md") && briefing.SourceCandidate(file.Path) {
		return nil, ReviewOmission{Cause: "example"}
	}
	if !briefing.SourceCandidate(file.Path) || !briefing.CanMaskAssignments(file.Path) {
		return nil, ReviewOmission{Cause: "file_type"}
	}
	var admitted []changes.Diff
	hidden := false
	closed := true
	line := 0
	for _, part := range parts {
		if len(part.Files) != 1 || part.Files[0].Path != file.Path || sensitive.prefixed.MatchString(part.Context) || sensitive.long.MatchString(part.Context) {
			return nil, ReviewOmission{}
		}
		if openAssignment.MatchString(part.Context) {
			return nil, ReviewOmission{Cause: "boundary"}
		}
		for _, hit := range sensitive.assignment.FindAllString(part.Context, -1) {
			if strings.ContainsAny(hit, "\r\n") {
				return nil, ReviewOmission{Cause: "boundary"}
			}
		}
		part, _ = part.WithoutSurrounding()
		masked, n, ok := part.RedactRows(func(_ int, text string) bool {
			if !sensitive.assignment.MatchString(text) {
				return false
			}
			hidden = true
			closed = closed && (briefing.ClosedAssignment(text) || file.PlainCS() && privateStringDefault(text))
			return true
		})
		// The larger allowance only applies to a complete change.
		if !ok || len(masked.Context) > maxEvidenceDiff {
			return nil, ReviewOmission{}
		}
		if !briefing.SafeContextText(masked.Context) {
			return nil, ReviewOmission{Cause: "additional_match"}
		}
		if blocked, _ := screenChange(masked); blocked {
			return nil, ReviewOmission{}
		}
		if line == 0 {
			line = n
		}
		if !masked.ContextOnly {
			admitted = append(admitted, masked)
		}
	}
	if !closed {
		visible, gap := beforeAssignment(parts, file.Path, line)
		if len(visible) == 0 {
			gap.Cause = "boundary"
		}
		return visible, gap
	}
	if !hidden || len(admitted) == 0 {
		return nil, ReviewOmission{}
	}
	// Only an isolated, closed assignment can leave the other visible
	// operations searchable in independent callers. Never mark a prefix.
	for i := range admitted {
		admitted[i].Files[0].IsolatedRows = true
	}
	return admitted, ReviewOmission{Reason: "redacted", Cause: "rows", Line: line}
}

// A value may continue across lines or review sections. Never guess where
// it ends. For a new file only, keep the contiguous prefix before the first
// match. A modified file's diff could start halfway through a value.
// The entire file must already have passed the other screening rules.
func beforeAssignment(parts []changes.Diff, path string, first int) ([]changes.Diff, ReviewOmission) {
	if first <= 1 {
		return nil, ReviewOmission{}
	}
	var admitted []changes.Diff
	next := 1
	for _, part := range parts {
		if !strings.HasPrefix(part.Context, "--- /dev/null\n+++ b/"+path+"\n") {
			return nil, ReviewOmission{}
		}
		hidden := false
		masked, n, ok := part.RedactRows(func(_ int, text string) bool {
			hidden = hidden || sensitive.assignment.MatchString(text)
			return hidden
		})
		if !ok || hidden && n != first {
			return nil, ReviewOmission{}
		}
		if hidden {
			start, _, found := strings.Cut(masked.Context, "\n[hidden]\n")
			if !found {
				return nil, ReviewOmission{}
			}
			masked.Context = start + "\n[hidden]\n"
		}
		for _, span := range masked.Files[0].Lines {
			if span[0] != next || span[1] < next || span[1] >= first {
				return nil, ReviewOmission{}
			}
			next = span[1] + 1
		}
		if !masked.ContextOnly {
			admitted = append(admitted, masked)
		}
		if hidden {
			if next == first && len(admitted) > 0 {
				return admitted, ReviewOmission{Reason: "redacted", Cause: "tail", Line: first}
			}
			break
		}
	}
	return nil, ReviewOmission{}
}

// Describe why the change was withheld using fixed labels. Never copy
// matched text (or a base-side line number) into the local report.
func withheldChange(part changes.Diff, line int) ReviewOmission {
	o := ReviewOmission{Reason: "withheld", Line: line}
	if line > 0 {
		o.Cause = "assignment"
		return o
	}
	if len(part.Files) != 1 || !part.InventoryComplete || part.Partial || part.Truncated {
		return o
	}
	if sensitive.prefixed.MatchString(part.Context) || sensitive.long.MatchString(part.Context) {
		o.Cause = "format"
		file := ""
		for row := range strings.Lines(part.Context) {
			if row == "+++ b/"+part.Files[0].Path+"\n" {
				file = part.Files[0].Path
			}
			if sensitive.prefixed.MatchString(row) || sensitive.long.MatchString(row) {
				o.Line, _ = addedSource(part, file, row)
				break
			}
		}
		return o
	}
	for row := range strings.Lines(part.Context) {
		if strings.HasPrefix(row, "-") && !strings.HasPrefix(row, "--- ") && sensitive.assignment.MatchString(row) {
			o.Cause = "removed"
			break
		}
	}
	return o
}
