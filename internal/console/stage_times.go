package console

import (
	"slices"
	"time"
)

// Stage times count wall time once, independent of the number of workers.
// One row per stage, in order of first use. For an active stage, MS covers
// prior visits only. The client adds the current interval from live.since.
type stageTime struct {
	Stage  string `json:"stage"`
	MS     int64  `json:"ms"`
	Visits int    `json:"visits"`
}

func knownStage(name string) bool {
	switch name {
	case "access", "fetch", "map", "inventory", "search", "review", "synthesis", "verify", "publish", "finalize":
		return true
	}
	return false
}

// Close the current interval at the same millisecond boundary that opens
// the next. Rounding the length of each visit would lose time on fast jobs.
// A clock reversal drops the optional measurement for this run.
func (v *liveActivity) changeStage(next string, now time.Time) {
	rows := v.StageTimes
	previous := slices.IndexFunc(rows, func(t stageTime) bool { return t.Stage == v.Stage })
	if previous < 0 || now.Before(v.Since) {
		v.StageTimes = nil
	} else {
		rows[previous].MS += now.UnixMilli() - v.Since.UnixMilli()
		if i := slices.IndexFunc(rows, func(t stageTime) bool { return t.Stage == next }); i >= 0 {
			rows[i].Visits++
		} else {
			v.StageTimes = append(rows, stageTime{Stage: next, Visits: 1})
		}
	}
	v.Stage, v.Since = next, now
}

// Do not infer timings for older runs. A saved breakdown is only usable
// if every active millisecond is accounted for, excluding time in queue.
func validStageTimes(rows []stageTime, start, end *time.Time) bool {
	if len(rows) == 0 || start == nil || end == nil || start.IsZero() || end.Before(*start) || rows[0].Stage != "access" {
		return false
	}
	remaining := end.UnixMilli() - start.UnixMilli()
	seen := make(map[string]bool)
	for _, row := range rows {
		if !knownStage(row.Stage) || seen[row.Stage] || row.MS < 0 || row.MS > remaining || row.Visits <= 0 || row.Visits > 1_000_000 {
			return false
		}
		seen[row.Stage] = true
		remaining -= row.MS
	}
	return remaining == 0
}
