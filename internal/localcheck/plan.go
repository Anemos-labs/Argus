package localcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/review"
)

const maxPlanBytes = 128 << 10

var (
	errPlan     = errors.New("choose a valid Argus fix plan saved from a review")
	errPlanBase = errors.New("the reviewed commit must be available locally and part of this branch's history. Check the pull request and revision")
)

type FollowUpReport struct {
	Repo     string         `json:"repo"`
	Number   int            `json:"number"`
	Head     string         `json:"head"`
	Findings []FollowUpItem `json:"findings"`
}

type FollowUpItem struct {
	review.PlanItem
	changes.LineState
}

// LoadPlan reads only the regular file named on the command line. Reject
// oversized or unfamiliar inputs without reflecting any content in errors.
func LoadPlan(name string) (*review.FixPlan, error) {
	meta, err := os.Lstat(name)
	if err != nil || !meta.Mode().IsRegular() || meta.Size() > maxPlanBytes {
		return nil, errPlan
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, errPlan
	}
	defer file.Close()
	if after, err := file.Stat(); err != nil || !os.SameFile(meta, after) {
		return nil, errPlan
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPlanBytes+1))
	if err != nil || len(data) > maxPlanBytes || !utf8.Valid(data) {
		return nil, errPlan
	}
	var p review.FixPlan
	var entries []json.RawMessage
	if !planFields(data, map[string]any{"format": &p.Format, "repo": &p.Repo, "number": &p.Number, "head": &p.Head, "findings": &entries}) || len(entries) > review.MaxFindingSummaries {
		return nil, errPlan
	}
	for _, entry := range entries {
		var f review.PlanItem
		if !planFields(entry, map[string]any{"path": &f.Path, "line": &f.Line, "severity": &f.Severity}) {
			return nil, errPlan
		}
		p.Findings = append(p.Findings, f)
	}
	if !p.Valid() {
		return nil, errPlan
	}
	return &p, nil
}

// Every field is required exactly once. Avoid accepting a different
// revision or location through repeated fields or case-insensitive names.
func planFields(data []byte, fields map[string]any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	for dec.More() {
		name, err := dec.Token()
		key, ok := name.(string)
		if err != nil || !ok || fields[key] == nil || dec.Decode(fields[key]) != nil {
			return false
		}
		delete(fields, key)
	}
	end, err := dec.Token()
	return err == nil && end == json.Delim('}') && len(fields) == 0 && dec.Decode(new(any)) == io.EOF
}

func (r *Report) recordProgress(p *review.FixPlan, results []changes.LineState) {
	r.FollowUp = &FollowUpReport{Repo: p.Repo, Number: p.Number, Head: p.Head}
	for i, item := range p.Findings {
		r.FollowUp.Findings = append(r.FollowUp.Findings, FollowUpItem{item, results[i]})
		if results[i].Status == "unknown" {
			r.Gaps = true
		}
	}
}
