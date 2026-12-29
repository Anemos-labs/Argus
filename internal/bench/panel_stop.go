package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/harness"
)

// A closed set of session labels stays in the private counter archive. Never
// serialize an error, stderr, worker identifier, provider response or command.
type panelStop harness.PanelFailure

func panelStopFrom(err error) *panelStop {
	var f *harness.PanelFailure
	if !errors.As(err, &f) || !f.Valid() {
		return nil
	}
	value := panelStop(*f)
	return &value
}

func (p *panelStop) UnmarshalJSON(raw []byte) error {
	var labels harness.PanelFailure
	if !reportShape(raw, "panel_stop") || json.Unmarshal(raw, &labels) != nil || !labels.Valid() {
		return errors.New("invalid panel stop labels")
	}
	*p = panelStop(labels)
	return nil
}

func (a archive) panelStops() string {
	counts := map[string]int{}
	for _, t := range a.Plan.tasks() {
		for _, x := range a.Trials[t.key()] {
			if x.Failure != "panel_session" {
				continue
			}
			row := fmt.Sprintf("|%s|Unclassified|—|—|", t.arm.ID)
			if p := x.PanelStop; (*harness.PanelFailure)(p).Valid() {
				row = fmt.Sprintf("|%s|%s|%s|%s|", t.arm.ID, p.Role, p.Stage, p.Reason)
			}
			counts[row]++
		}
	}
	if len(counts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Panel session failures\n\n")
	b.WriteString("|Config|Role|Stage|Reason|Attempts|\n|---|---|---|---|---:|\n")
	for _, row := range slices.Sorted(maps.Keys(counts)) {
		fmt.Fprintf(&b, "%s%d|\n", row, counts[row])
	}
	b.WriteString("\nOne primary failure per failed session attempt, including retries. Canceled peers do not count separately. Unclassified attempts have no recorded detail. A reason describes what the harness observed and cannot establish the underlying cause.\n")
	return b.String()
}
