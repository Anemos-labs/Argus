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

type panelRejection harness.PanelRejection

func (r *panelRejection) valid(team int) bool {
	return (*harness.PanelRejection)(r).Valid() && (r.Usable == nil || *r.Usable < team)
}

func panelRejectionFrom(err error, team int) *panelRejection {
	var r *harness.PanelRejection
	if !errors.As(err, &r) || !(*panelRejection)(r).valid(team) {
		return nil
	}
	value := panelRejection{Reason: r.Reason}
	if r.Usable != nil {
		n := *r.Usable
		value.Usable = &n
	}
	return &value
}

func (p *panelRejection) UnmarshalJSON(raw []byte) error {
	var labels harness.PanelRejection
	if !reportShape(raw, "panel_rejection") || json.Unmarshal(raw, &labels) != nil || !labels.Valid() {
		return errors.New("invalid panel rejection counters")
	}
	*p = panelRejection(labels)
	return nil
}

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
	rejected := map[string]int{}
	for _, t := range a.Plan.tasks() {
		for _, x := range a.Trials[t.key()] {
			if x.Failure == "panel_workers" {
				row := fmt.Sprintf("|%s|Unclassified|—|", t.arm.ID)
				if r := x.Rejected; r.valid(t.arm.Team) {
					n := "—"
					if r.Usable != nil {
						n = fmt.Sprintf("%d/%d", *r.Usable, t.arm.Team)
					}
					row = fmt.Sprintf("|%s|%s|%s|", t.arm.ID, r.Reason, n)
				}
				rejected[row]++
			}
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
	var b strings.Builder
	if len(rejected) > 0 {
		b.WriteString("\n## Rejected panel evidence\n\n")
		b.WriteString("|Config|Reason|Usable ballots|Attempts|\n|---|---|---:|---:|\n")
		for _, row := range slices.Sorted(maps.Keys(rejected)) {
			fmt.Fprintf(&b, "%s%d|\n", row, rejected[row])
		}
		b.WriteString("\nEvery required worker must supply a usable assessment. An invalid ballot or an oversized request can prevent coordination after all workers finish. A dash means no count is available.\n")
	}
	if len(counts) == 0 {
		return b.String()
	}
	b.WriteString("\n## Panel session failures\n\n")
	b.WriteString("|Config|Role|Stage|Reason|Attempts|\n|---|---|---|---|---:|\n")
	for _, row := range slices.Sorted(maps.Keys(counts)) {
		fmt.Fprintf(&b, "%s%d|\n", row, counts[row])
	}
	b.WriteString("\nOne primary failure per failed session attempt, including retries. Canceled peers do not count separately. Unclassified attempts have no recorded detail. A reason describes what the harness observed and cannot establish the underlying cause.\n")
	return b.String()
}
