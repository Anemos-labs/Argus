package console

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// FindingFeedback belongs to one immutable finding in its enclosing Run.
// The project, pull request and full reviewed head already live on that run.
type FindingFeedback struct {
	Index     int       `json:"index"`
	Outcome   string    `json:"outcome"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// FeedbackSummary counts the current ratings on retained PR findings. The
// rated sample is self-selected and cannot estimate overall review precision.
type FeedbackSummary struct {
	Eligible  int `json:"eligible"`
	Rated     int `json:"rated"`
	Helpful   int `json:"helpful"`
	Incorrect int `json:"incorrect"`
	Duplicate int `json:"duplicate"`
	FollowUp  int `json:"followUp"`
}

const maxFeedbackFindings = 100 // matches the runner's retained summary bound

var feedbackHead = regexp.MustCompile(`^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)

func feedbackOutcome(outcome string) bool {
	switch outcome {
	case "helpful", "incorrect", "duplicate", "follow_up":
		return true
	}
	return false
}

func feedbackRun(r *Run) bool {
	return r.ID != "" && r.ProjectID != "" && r.Number > 0 && r.FinishedAt != nil &&
		(r.Status == "completed" || r.Status == "partial") && feedbackHead.MatchString(r.Head)
}

// The runner records only corroborated, actionable summaries. Check quorum
// again for old records that predate independent confirmation counts.
func feedbackEligible(r *Run, index int) bool {
	if index < 0 || index >= len(r.Findings) || index >= maxFeedbackFindings {
		return false
	}
	minimum := 2
	if r.Depth == "deep" {
		minimum = 3
	}
	f := &r.Findings[index]
	return f.Confirms >= minimum && f.Line > 0 && strings.TrimSpace(f.Title) != "" && strings.TrimSpace(f.Path) != ""
}

// The stored order provides a uniqueness check without allocating a map.
// Runs written before feedback was introduced have no votes.
func validFeedback(r Run) bool {
	if len(r.Feedback) == 0 {
		return true
	}
	if !feedbackRun(&r) || len(r.Feedback) > min(len(r.Findings), maxFeedbackFindings) {
		return false
	}
	last := -1
	for _, vote := range r.Feedback {
		if vote.Index <= last || !feedbackEligible(&r, vote.Index) || !feedbackOutcome(vote.Outcome) ||
			vote.UpdatedAt.IsZero() || vote.UpdatedAt.Location() != time.UTC {
			return false
		}
		last = vote.Index
	}
	return true
}

func feedbackTotals(runs []Run) map[string]FeedbackSummary {
	totals := make(map[string]FeedbackSummary)
	for i := range runs {
		r := &runs[i]
		if !feedbackRun(r) {
			continue
		}
		n := totals[r.ProjectID]
		for index := range min(len(r.Findings), maxFeedbackFindings) {
			if feedbackEligible(r, index) {
				n.Eligible++
			}
		}
		if validFeedback(*r) {
			for _, vote := range r.Feedback {
				n.Rated++
				switch vote.Outcome {
				case "helpful":
					n.Helpful++
				case "incorrect":
					n.Incorrect++
				case "duplicate":
					n.Duplicate++
				case "follow_up":
					n.FollowUp++
				}
			}
		}
		totals[r.ProjectID] = n
	}
	return totals
}

type feedbackRequest struct {
	head    string
	index   int
	outcome string
}

// The request and the saved vote each contain exactly three scalar fields.
// Reject omissions, nulls, repeated fields and aliases. In particular, a
// missing index must never attach feedback to the first finding.
func decodeFeedback(raw []byte, third string) (int, string, string, error) {
	invalid := errors.New("invalid finding feedback")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return 0, "", "", invalid
	}
	index := -1
	var outcome, value string
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return 0, "", "", invalid
		}
		token, err := d.Token()
		if err != nil {
			return 0, "", "", invalid
		}
		switch key {
		case "index":
			number, ok := token.(json.Number)
			n, err := number.Int64()
			if !ok || err != nil || index >= 0 || n < 0 || n >= maxFeedbackFindings {
				return 0, "", "", invalid
			}
			index = int(n)
		case "outcome":
			text, ok := token.(string)
			if !ok || outcome != "" || text == "" {
				return 0, "", "", invalid
			}
			outcome = text
		case third:
			text, ok := token.(string)
			if !ok || value != "" || text == "" {
				return 0, "", "", invalid
			}
			value = text
		default:
			return 0, "", "", invalid
		}
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || index < 0 || value == "" || outcome == "" {
		return 0, "", "", invalid
	}
	return index, outcome, value, nil
}

func (v *feedbackRequest) UnmarshalJSON(raw []byte) error {
	index, outcome, head, err := decodeFeedback(raw, "head")
	if err != nil || !feedbackHead.MatchString(head) || (outcome != "clear" && !feedbackOutcome(outcome)) {
		return errors.New("invalid finding feedback request")
	}
	v.head, v.index, v.outcome = head, index, outcome
	return nil
}

func (v *FindingFeedback) UnmarshalJSON(raw []byte) error {
	index, outcome, stamp, err := decodeFeedback(raw, "updatedAt")
	if err != nil || !feedbackOutcome(outcome) {
		return errors.New("invalid stored feedback")
	}
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || at.IsZero() || !strings.HasSuffix(stamp, "Z") {
		return errors.New("invalid feedback timestamp")
	}
	*v = FindingFeedback{Index: index, Outcome: outcome, UpdatedAt: at}
	return nil
}

// Retain the previous backing array for readers of an earlier catalog
// snapshot, including when a replacement or removal changes the same index.
func (v feedbackRequest) update(old []FindingFeedback) ([]FindingFeedback, bool) {
	pos, found := slices.BinarySearchFunc(old, v.index, func(vote FindingFeedback, index int) int {
		return cmp.Compare(vote.Index, index)
	})
	if found && old[pos].Outcome == v.outcome || !found && v.outcome == "clear" {
		return old, false
	}
	next := slices.Clone(old)
	if v.outcome == "clear" {
		return slices.Delete(next, pos, pos+1), true
	}
	vote := FindingFeedback{Index: v.index, Outcome: v.outcome, UpdatedAt: time.Now().UTC()}
	if found {
		next[pos] = vote
		return next, true
	}
	return slices.Insert(next, pos, vote), true
}

func (s *Service) findingFeedback(w http.ResponseWriter, r *http.Request) {
	var req feedbackRequest
	if !body(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	project := s.db.project(r.PathValue("id"))
	run := s.db.run(r.PathValue("run"))
	if project == nil || run == nil || run.ProjectID != project.ID {
		reject(w, 404, "Review not found for this project.")
		return
	}
	if req.head != run.Head {
		reject(w, 409, "The reviewed revision does not match. Refresh the review.")
		return
	}
	if !feedbackRun(run) || !feedbackEligible(run, req.index) {
		reject(w, 409, "Only corroborated findings on a finished pull request review can be rated.")
		return
	}
	if r.Context().Err() != nil {
		reject(w, 408, "Request ended before feedback was saved.")
		return
	}
	votes, changed := req.update(run.Feedback)
	if changed {
		next := s.db.clone()
		next.run(run.ID).Feedback = votes
		if !s.commit(next) {
			reject(w, 500, "Could not save feedback.")
			return
		}
	}
	ok(w)
}
