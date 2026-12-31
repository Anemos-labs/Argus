package review

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

// ContextCitations measures which edit locations and outside files were
// linked in predicted examples. It cannot establish whether a prediction
// is correct. Never save its inputs, outputs, paths or coordinates.
type ContextCitations struct {
	Edits  int `json:"edits"`
	Source int `json:"source"`
	Tests  int `json:"tests"`
	Docs   int `json:"docs"`
}

type caseLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

type behaviorCase struct {
	caseLocation
	Support  caseLocation `json:"support"`
	Input    string       `json:"input"`
	Expected string       `json:"expected"`
	Actual   string       `json:"actual"`
	Result   string       `json:"result"`
}

type citations struct {
	locations map[caseLocation]bool
	outside   map[string]bool
}

// Prediction fields are optional and independent of findings. A malformed
// case cannot reject an otherwise sound ballot, add a vote or count a file
// toward review coverage.
func examples(raw string) []behaviorCase {
	if len(raw) > 64<<10 {
		return nil
	}
	var data struct {
		Cases []behaviorCase `json:"cases"`
	}
	if json.Unmarshal([]byte(answerBody(raw)), &data) != nil || len(data.Cases) > 6 {
		return nil
	}
	return data.Cases
}

// Process only qualified readers in a completed pass. A coordinator may
// repeat a reader's examples. It must not count as independent evidence.
func (r *reviewContext) recordCitations(job *batchPass) {
	if r == nil || r.files.paths == nil || len(job.search.prior)+len(job.search.added) == 0 {
		return
	}
	for id, raw := range job.workers {
		if strings.HasSuffix(id, "/main") {
			continue
		}
		vote, ok := decodeAnswer(raw)
		if !ok {
			continue
		}
		added := job.search.added
		if limit, early := job.search.before[id]; early {
			added = added[:limit]
		}
		for _, c := range examples(raw) {
			if c.Result != "pass" && c.Result != "fail" || strings.TrimSpace(c.Input) == "" ||
				strings.TrimSpace(c.Expected) == "" || strings.TrimSpace(c.Actual) == "" ||
				!slices.Contains(vote.Checked, c.Path) || !r.files.paths[c.Path].edited {
				continue
			}
			if _, quoted := findingQuote(job.diff, c.Path, c.Line); !quoted ||
				!slices.ContainsFunc(job.diff.Files, func(f changes.File) bool { return f.Path == c.Path }) {
				continue
			}
			p := c.Support
			f := r.files.paths[p.Path]
			shown := func(s briefing.Span) bool {
				return s.Path == p.Path && s.Revision == "" && s.Kind != "earlier" && s.Start <= p.Line && p.Line <= s.End
			}
			if f.edited || f.kind == "" || p.Line < 1 ||
				(!slices.ContainsFunc(job.search.prior, shown) && !slices.ContainsFunc(added, shown)) {
				continue
			}
			r.cited.add(c.caseLocation, p.Path)
		}
	}
}

func (d *citations) add(edit caseLocation, path string) {
	if d.locations == nil {
		d.locations = map[caseLocation]bool{}
		d.outside = map[string]bool{}
	}
	d.outside[path] = true
	d.locations[edit] = true
}

// A later pass can identify an earlier source excerpt as a test. Use the
// same categories as the file summary at each progress update.
func (d citations) snapshot(files contextTally) *ContextCitations {
	if len(d.locations) == 0 {
		return nil
	}
	v := &ContextCitations{Edits: len(d.locations)}
	for p := range d.outside {
		switch files.paths[p].kind {
		case "source":
			v.Source++
		case "test":
			v.Tests++
		case "docs", "guidance":
			v.Docs++
		}
	}
	return v
}
