package memory

import "time"

// HealthBreakdown separates one project's notes from its visible shared
// policies. Each field contains only counts. Policies can be visible in more
// than one project's breakdown.
type HealthBreakdown struct {
	Project      HealthGroup  `json:"project"`
	Policies     HealthGroup  `json:"policies"`
	StaleReasons StaleReasons `json:"staleReasons"`
}

// HealthGroup counts each visible entry once by status and once by age since
// human confirmation. ActiveExpiry counts only active entries, by time left.
type HealthGroup struct {
	Active          int           `json:"active"`
	Pending         int           `json:"pending"`
	Stale           int           `json:"stale"`
	Expired         int           `json:"expired"`
	ConfirmationAge HealthWindows `json:"confirmationAge"`
	ActiveExpiry    HealthWindows `json:"activeExpiry"`
}

// HealthWindows uses disjoint durations with inclusive upper bounds. A day
// is exactly 24 hours. Unknown includes missing or reversed timestamps.
type HealthWindows struct {
	WithinDay         int `json:"withinDay"`         // 0 through 24 hours
	OneToSevenDays    int `json:"oneToSevenDays"`    // over 1 day through 7 days
	SevenToThirtyDays int `json:"sevenToThirtyDays"` // over 7 days through 30 days
	OverThirtyDays    int `json:"overThirtyDays"`    // over 30 days
	Unknown           int `json:"unknown"`
}

func (w *HealthWindows) add(start, end time.Time) {
	const day = 24 * time.Hour
	d := end.Sub(start)
	switch {
	case start.IsZero() || end.IsZero() || d < 0:
		w.Unknown++
	case d <= day:
		w.WithinDay++
	case d <= 7*day:
		w.OneToSevenDays++
	case d <= 30*day:
		w.SevenToThirtyDays++
	default:
		w.OverThirtyDays++
	}
}

// StaleReasons partitions currently stale project notes by whether this
// confirmation ever obtained a proof. A failed first check means missing
// or unsuitable evidence. Later failures retain only the previous proof.
// A mode change, content edit, removal or replacement can look identical.
// A lookup error leaves the saved proof untouched and adds no stale reason.
type StaleReasons struct {
	UnavailableAtFirstCheck      int `json:"unavailableAtFirstCheck"`
	ChangedOrUnavailableAfterPin int `json:"changedOrUnavailableAfterPin"`
}

// ExplainHealth uses the same Store.List(scope) snapshot and time as Health.
// It reads no repository or store, and never mutates the supplied entries.
func ExplainHealth(entries []Entry, now time.Time) HealthBreakdown {
	var result HealthBreakdown
	for _, e := range entries {
		e.expire(now)
		group := &result.Project
		if e.Org {
			group = &result.Policies
		}
		group.ConfirmationAge.add(e.ConfirmedAt, now)
		switch e.Status {
		case Active:
			group.Active++
			group.ActiveExpiry.add(now, e.ExpiresAt)
		case Pending:
			group.Pending++
		case Stale:
			group.Stale++
			if !e.Org {
				if e.VerifiedAt.IsZero() {
					result.StaleReasons.UnavailableAtFirstCheck++
				} else {
					result.StaleReasons.ChangedOrUnavailableAfterPin++
				}
			}
		case Expired:
			group.Expired++
		}
	}
	return result
}
