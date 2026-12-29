package memory

import "time"

// HealthSummary describes the entries visible in a project, including its
// shared policies. ExpiringSoon and VerificationDue are subsets of Active.
type HealthSummary struct {
	Active          int       `json:"active"`
	Pending         int       `json:"pending"`
	Stale           int       `json:"stale"`
	Expired         int       `json:"expired"`
	ExpiringSoon    int       `json:"expiringSoon"`
	VerificationDue int       `json:"verificationDue"`
	EvidencePaths   int       `json:"evidencePaths"`
	Shared          int       `json:"shared"`
	NextExpiry      time.Time `json:"nextExpiry,omitzero"`
}

// Health computes operator reminders from List's snapshot without reading
// source, writing a proof or changing eligibility. A reminder is due in the
// final quarter of the human confirmation period, up to seven days early.
func Health(entries []Entry, now time.Time) HealthSummary {
	const week = 7 * 24 * time.Hour
	var h HealthSummary
	paths := make(map[string]struct{})
	for _, e := range entries {
		e.expire(now)
		if e.Org {
			h.Shared++
		}
		switch e.Status {
		case Active:
			h.Active++
			if h.NextExpiry.IsZero() || e.ExpiresAt.Before(h.NextExpiry) {
				h.NextExpiry = e.ExpiresAt
			}
			if e.ExpiresAt.Sub(now) <= min(week, e.ExpiresAt.Sub(e.ConfirmedAt)/4) {
				h.ExpiringSoon++
			}
			if !e.Org && (e.VerifiedAt.IsZero() || now.Sub(e.VerifiedAt) >= week) {
				h.VerificationDue++
			}
		case Pending:
			h.Pending++
		case Stale:
			h.Stale++
		case Expired:
			h.Expired++
		}
		if !e.Org && (e.Status == Active || e.Status == Pending) {
			for _, path := range e.Paths {
				paths[path] = struct{}{}
			}
		}
	}
	h.EvidencePaths = len(paths)
	return h
}
