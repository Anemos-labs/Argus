package review

import (
	"fmt"
	"slices"

	"github.com/anemos-labs/argus/internal/codemap"
)

// SuggestedCheck stores one local, revision-bound observation. Even an
// ordinary review retains no path, name, excerpt or free-form advice here.
type SuggestedCheck struct {
	Base   string `json:"base"`
	Head   string `json:"head"`
	Kind   string `json:"kind"`
	Before int    `json:"before"`
	After  int    `json:"after"`
}

func (r *reviewContext) suggestCheck(report *Report, out *Outcome, roots []string) {
	if len(r.contracts) == 0 {
		return
	}
	ranges := map[string][][2]int{}
	for _, edit := range report.Changes {
		ranges[edit.File] = append(ranges[edit.File], edit.Lines...)
	}
	spot := r.target(roots, func(name string, line int) bool {
		return slices.ContainsFunc(ranges[name], func(span [2]int) bool { return span[0] <= line && line <= span[1] })
	})
	if spot.path != "" {
		out.SuggestedCheck = spot.suggestion(out.Base, out.Head)
		if !out.Restricted && complete(report) && out.Coverage.Paths == out.Coverage.Verified && reportFieldOK(spot.path) {
			report.brief.check = spot.suggestion(report.Base, report.Commit)
			report.brief.checkAt = Cite{File: spot.path, Line: spot.Line}
		}
	}
}

// Render only known categories and bounded counts, including when a saved
// review is published later. Counts alone cannot establish a regression.
func (c *SuggestedCheck) instructions() (string, string) {
	if c == nil || c.Before == c.After || min(c.Before, c.After) < 0 || max(c.Before, c.After) > 100_000 {
		return "", ""
	}
	more := c.After > c.Before
	switch c.Kind {
	case codemap.TSParameters, codemap.GoParameters:
		label := "Parameters on one exported Go signature"
		if c.Kind == codemap.TSParameters {
			label = "Required arguments on one TypeScript export"
		}
		if more {
			return label, "Try an existing caller with the old arguments, then supply the new ones. Check how it handles missing input."
		}
		return label, "Try a call with the old arguments. Check where the removed inputs used to affect the result."
	case codemap.JSParameters:
		return "Named parameters on one JavaScript function", "Try an older caller and check how missing or extra arguments affect the result."
	case codemap.PythonRequired:
		return "Parameters without defaults on one Python function", "Try a call written for the old signature. Check both positional and keyword arguments where supported."
	case codemap.PythonDefaults:
		return "Parameters with defaults on one Python function", "Compare an existing call that omits optional arguments with one that passes them explicitly."
	case codemap.TSProperties:
		label := "Required properties on one TypeScript interface"
		if more {
			return label, "Type-check an object built by an existing caller. Try it with and without the newly required properties."
		}
		return label, "Try an object without the formerly required properties. Check how consumers handle missing values."
	case codemap.JSONFields:
		label := "Named JSON tags on one Go struct"
		if more {
			return label, "Read an older payload, then write it back. Check which fields appear when the new values are empty."
		}
		return label, "Read an older payload and write it back. Check whether existing consumers still get the fields they need."
	}
	return "", ""
}

func (c *SuggestedCheck) section(base, head string, verified, room int, location string) string {
	if c == nil || verified < 1 || room <= 0 || c.Base != base || c.Head != head || !localPair(base, head) {
		return ""
	}
	label, tip := c.instructions()
	if label == "" {
		return ""
	}
	if location != "" {
		location = " · " + location
	}
	body := fmt.Sprintf("\n> [!TIP]\n> **What to test**%s  \n> %s **%d → %d**  \n> %s\n\n", location, label, c.Before, c.After, tip)
	if len(body) > room {
		return ""
	}
	return body
}

func (b reviewBrief) suggestion(repo, base, head string, verified, room int) string {
	if b.head != head || b.check == nil || !reportFieldOK(b.checkAt.File) {
		return ""
	}
	location, ok := renderedLocation(repo, head, b.checkAt)
	if !ok {
		return ""
	}
	return b.check.section(base, head, verified, room, location)
}
