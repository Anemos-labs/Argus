package review

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

type Report struct {
	Scan     string    `json:"scan"`
	Commit   string    `json:"commit"`
	Base     string    `json:"base"`
	Depth    string    `json:"depth"`
	Phase    string    `json:"phase"`
	Counts   Counts    `json:"counts"`
	Findings []Finding `json:"findings"`
	Changes  []Change  `json:"changes"`
	// Seams are where two parts of the change, or the change and the code it talks to, meet: each checked from both sides.
	Seams []Seam `json:"seams"`
	Map   struct {
		Scan   string `json:"scan"`
		Commit string `json:"commit"`
		Nodes  []Node `json:"nodes"`
	} `json:"-"`
}

type Change = struct {
	File  string   `json:"file"`
	Lines [][2]int `json:"lines"`
}

type Seam struct {
	ID       string   `json:"id"`
	A        string   `json:"a"`
	B        string   `json:"b"`
	Edges    []string `json:"edges"`
	Checked  string   `json:"checked"`
	Contract []Cite   `json:"contract"`
}

type Counts struct {
	Files     int `json:"files"`
	Funcs     int `json:"funcs"`
	Lines     int `json:"lines"`
	Shards    int `json:"shards"`
	Mapped    int `json:"mapped"`
	Hunted    int `json:"hunted"`
	Points    int `json:"points"`
	Edges     int `json:"edges"`
	Leads     int `json:"leads"`
	Open      int `json:"open"`
	Confirmed int `json:"confirmed"`
	Unproven  int `json:"unproven"`
	Rejected  int `json:"rejected"`
	Disputed  int `json:"disputed"`
	Deferred  int `json:"deferred"`
}

type Cite struct {
	File  string `json:"file"`
	Line  int    `json:"line"`
	Quote string `json:"quote"`
}

type Step struct {
	Cite
	Note string `json:"note"`
}

type Verdict = struct {
	By      string `json:"by"`
	Role    string `json:"role"`
	Confirm bool   `json:"confirm"`
	Note    string `json:"note"`
}

type Finding struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Category string    `json:"category"`
	Severity string    `json:"severity"`
	Status   string    `json:"status"`
	Impact   string    `json:"impact"`
	Claim    string    `json:"claim"`
	Trace    []Step    `json:"trace"`
	Fix      string    `json:"fix"`
	By       string    `json:"by"`
	Confirms int       `json:"confirms"`
	Rejects  int       `json:"rejects"`
	Verdicts []Verdict `json:"verdicts"`
	Anchor   *Cite     `json:"anchor"`

	// Distinguishes separate occurrences of an identical line in one file.
	// Derived from the current report, never supplied by a model.
	occurrence int
}

type Node struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Lane    string `json:"lane"`
	Summary string `json:"summary"`
}

var sevOrder = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}

func Fingerprint(f Finding) string {
	c := f.at()
	code := oneLine(c.Quote)
	if code == "" {
		code = oneLine(f.Title + " " + f.Claim)
	}
	if f.occurrence > 0 {
		code += fmt.Sprintf("\x00occurrence:%d", f.occurrence)
	}
	h := sha256.Sum256([]byte(f.Category + "\x00" + c.File + "\x00" + code))
	return hex.EncodeToString(h[:8])
}

func (f Finding) at() Cite {
	if f.Anchor != nil {
		return *f.Anchor
	}
	if len(f.Trace) > 0 {
		return f.Trace[len(f.Trace)-1].Cite
	}
	return Cite{}
}

func (f Finding) tally() (yes, no int) {
	if len(f.Verdicts) == 0 {
		return f.Confirms, f.Rejects
	}
	seen := map[string]bool{}
	for i := len(f.Verdicts) - 1; i >= 0; i-- {
		v := f.Verdicts[i]
		if v.By != "" {
			if v.By == f.By || seen[v.By] {
				continue
			}
			seen[v.By] = true
		}
		if v.Confirm {
			yes++
		} else {
			no++
		}
	}
	return
}

func (r *Report) actionable() (out []Finding, withheld int) {
	for _, f := range r.Findings {
		if f.Status != "confirmed" {
			continue
		}
		yes, no := f.tally()
		quoted := strings.TrimSpace(f.at().Quote) != ""
		for _, step := range f.Trace {
			quoted = quoted || strings.TrimSpace(step.Quote) != ""
		}
		if yes <= 0 || no < 0 || yes <= no || !quoted || strings.TrimSpace(f.Claim) == "" {
			withheld++
			continue
		}
		f.occurrence = 0
		out = append(out, f)
	}
	withheld = max(withheld, r.Counts.Confirmed-len(out))
	rank := func(s string) int {
		if order, ok := sevOrder[s]; ok {
			return order
		}
		return len(sevOrder)
	}
	// Repeated guard lines can be identical in separate functions. Assign
	// each a stable ordinal in source order, then rank findings for display.
	// This keeps the original fingerprint for the first occurrence and
	// collapses repeated observations of the same line to the highest severity.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].at(), out[j].at()
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return rank(out[i].Severity) < rank(out[j].Severity)
	})
	type occurrence struct{ line, count int }
	seen := make(map[string]occurrence)
	n := 0
	for _, f := range out {
		key, line := Fingerprint(f), f.at().Line
		prev := seen[key]
		if prev.count > 0 && prev.line == line {
			continue
		}
		f.occurrence = prev.count
		seen[key] = occurrence{line, prev.count + 1}
		out[n] = f
		n++
	}
	sort.SliceStable(out[:n], func(i, j int) bool {
		return rank(out[i].Severity) < rank(out[j].Severity)
	})
	return out[:n], withheld
}

func (r *Report) Inline() []Finding {
	all, _ := r.actionable()
	inline := all[:0]
	for _, f := range all {
		if f.Anchor != nil {
			inline = append(inline, f)
		}
	}
	return inline
}

func (r *Report) Unproven() []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Status == "unproven" {
			out = append(out, f)
		}
	}
	return out
}

func oneLine(s string) string {
	var b strings.Builder
	b.Grow(min(len(s), 4096))
	for word := range strings.FieldsSeq(s) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(word)
	}
	return b.String()
}
