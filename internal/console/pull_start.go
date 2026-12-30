package console

import (
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/reviewlimit"
)

// One read-only explanation for a revision already visible in the inbox
// or preview. No authors, other commits, raw receipts or model data.
// Called under the service lock. Never used by admission or scheduling.
func (db *catalog) startHint(p Project, number int, head string, automaticOrigin bool, now time.Time) string {
	if !p.Enabled || !p.Private || !p.Automatic {
		return ""
	}
	head = strings.ToLower(head)
	if !automaticOrigin || len(head) != 40 {
		return "preview"
	}
	if p.Polling && db.Watches[p.ID].Recorded(number, head) {
		return "recorded"
	}
	key := reviewlimit.Key{Number: number, Head: head}
	usage := db.AutomaticUsage[p.ID]
	if usage.Day == now.UTC().Format(time.DateOnly) && slices.Contains(usage.Keys, key) {
		return "started"
	}
	return ""
}

type listedPull struct {
	github.PullSummary
	ReviewStart string `json:"reviewStart,omitempty"`
}

type pullList struct {
	Pulls   []listedPull `json:"pulls"`
	Partial bool         `json:"partial"`
}

func (db *catalog) listedPulls(p Project, list github.Inbox, now time.Time) pullList {
	out := pullList{Pulls: make([]listedPull, len(list.Pulls)), Partial: list.Partial}
	for i, row := range list.Pulls {
		hint := db.startHint(p, row.Number, row.Head, row.AutomaticOrigin(p.Polling), now)
		out.Pulls[i] = listedPull{PullSummary: row, ReviewStart: hint}
	}
	return out
}
