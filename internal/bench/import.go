package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/harness"
)

const maxSummaryBytes = 4 << 20

type reportField struct {
	optional, nullable bool
}

// Derive the exact field names and presence rules once. The optional runtime
// and map diagnostics can be absent in older reports. Core metrics remain required.
func reportKeys[T any]() map[string]reportField {
	fields := map[string]reportField{}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[T]()) {
		if key, ok := f.Tag.Lookup("json"); ok && f.IsExported() {
			name, opts, _ := strings.Cut(key, ",")
			fields[name] = reportField{optional: opts == "omitempty", nullable: f.Type.Kind() == reflect.Pointer}
		}
	}
	return fields
}

var reportFields = map[string]map[string]reportField{
	"root":            reportKeys[Summary](),
	"configs":         reportKeys[Metrics](),
	"breakdown":       reportKeys[Breakdown](),
	"comparisons":     reportKeys[Comparison](),
	"diagnostics":     reportKeys[diagnostics](),
	"anchors":         reportKeys[anchorCounts](),
	"panel_stop":      reportKeys[panelStop](),
	"panel_rejection": reportKeys[panelRejection](),
}

var rowLimits = map[string]int{"configs": len(arms), "breakdown": maxStrata * len(arms), "comparisons": pairCount(len(arms))}

// The standard JSON decoder accepts repeated, missing and case-aliased keys.
// Validate shape and bound arrays before allocating any typed report slices.
func reportShape(raw []byte, root string) bool {
	if len(raw) == 0 || len(raw) > maxSummaryBytes || !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	delimiter := func(want json.Delim) bool {
		t, err := d.Token()
		return err == nil && t == want
	}
	var object func(string) bool
	object = func(name string) bool {
		if !delimiter('{') {
			return false
		}
		schema := reportFields[name]
		keys := map[string]bool{}
		for d.More() {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok || keys[key] {
				return false
			}
			keys[key] = true
			field, known := schema[key]
			if name == "failures" {
				if !slices.Contains(failures, key) {
					return false
				}
			} else if !known {
				return false
			}
			if limit := rowLimits[key]; limit > 0 {
				if !delimiter('[') {
					return false
				}
				for count := 0; d.More(); count++ {
					if count >= limit || !object(key) {
						return false
					}
				}
				if !delimiter(']') {
					return false
				}
			} else if key == "failures" || key == "anchors" {
				if !object(key) {
					return false
				}
			} else {
				token, err := d.Token()
				if err != nil {
					return false
				}
				if key == "runtime" && token != FileOnlyRuntime && token != EvidenceOnlyRuntime {
					return false
				}
				switch v := token.(type) {
				case nil:
					if !field.nullable {
						return false
					}
				case string:
					if len(v) > 128 {
						return false
					}
				case json.Number:
					if len(v) > 64 {
						return false
					}
				case bool:
				default:
					return false
				}
			}
		}
		for k, field := range schema {
			if !field.optional && !keys[k] {
				return false
			}
		}
		return delimiter('}')
	}
	if !object(root) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

// DecodeSummary validates an imported summary in memory. Reject version
// strings outside the public numeric formats, unknown keys, inconsistent
// counters and invalid timing or usage. Historical reports cannot resume work.
func DecodeSummary(b []byte) (Summary, error) {
	if !reportShape(b, "root") {
		return Summary{}, errors.New("invalid benchmark JSON shape")
	}
	var s Summary
	if decode(b, &s) != nil || !versionsOK(s.Assessment, s.Protocol, s.Version) || s.Model != harness.Model || s.Effort != harness.Effort || s.GeneratedAt.IsZero() || !hexDigest.MatchString(s.PlanID) ||
		!hexDigest.MatchString(s.Corpus) || s.Planned < 1 || s.Planned > maxTrials || len(s.Configs) < 1 || len(s.Configs) > len(arms) ||
		len(s.Breakdown) < len(s.Configs) || len(s.Breakdown) > maxStrata*len(s.Configs) || len(s.Comparisons) != pairCount(len(s.Configs)) {
		return Summary{}, errors.New("invalid benchmark summary")
	}
	if _, offset := s.GeneratedAt.Zone(); offset != 0 || s.GeneratedAt.Year() < 1 {
		return Summary{}, errors.New("invalid benchmark timestamp")
	}
	s.GeneratedAt = s.GeneratedAt.UTC()
	var planned, completed, failed, retries int
	byID := make(map[string]Metrics)
	for _, m := range s.Configs {
		if err := m.validate(s.Runtime == EvidenceOnlyRuntime); err != nil {
			return Summary{}, err
		}
		if _, seen := byID[m.ID]; seen || m.Planned*len(s.Configs) != s.Planned {
			return Summary{}, errors.New("inconsistent benchmark arms")
		}
		byID[m.ID] = m
		planned += m.Planned
		completed += m.Completed
		failed += m.Failed
		retries += m.Retries
	}
	if planned != s.Planned || completed != s.Completed || failed != s.Failed || retries != s.Retries {
		return Summary{}, errors.New("inconsistent benchmark totals")
	}
	if !s.breakdownOK(byID) {
		return Summary{}, errors.New("invalid benchmark breakdown")
	}
	seen := map[[2]string]bool{}
	for _, c := range s.Comparisons {
		key := [2]string{min(c.Left, c.Right), max(c.Left, c.Right)}
		if seen[key] {
			return Summary{}, errors.New("duplicate benchmark comparison")
		}
		seen[key] = true
		if !c.validFor(byID[c.Left], byID[c.Right]) {
			return Summary{}, errors.New("invalid benchmark comparison")
		}
	}
	return s, nil
}

func (c Comparison) validFor(left, right Metrics) bool {
	if left.ID == "" || right.ID == "" || left.ID == right.ID ||
		min(c.Wins, c.Ties, c.Losses, c.Excluded, c.Clusters) < 0 ||
		max(c.Wins, c.Ties, c.Losses, c.Excluded, c.Clusters) > left.Planned {
		return false
	}
	// The number of matched completions is bounded by the intersection of
	// two subsets of one fixed plan, even when the exact IDs are unavailable.
	if c.Pairs != c.Wins+c.Ties+c.Losses || c.Pairs+c.Excluded != left.Planned ||
		c.Pairs > min(left.Completed, right.Completed) || c.Pairs < left.Completed+right.Completed-left.Planned ||
		c.Clusters > c.Pairs || (c.Pairs > 0) != (c.Clusters > 0) {
		return false
	}
	if (c.Clusters > 1) != (c.Low95 != nil) || (c.Clusters > 1) != (c.High95 != nil) ||
		c.Low95 != nil && (*c.Low95 < -1 || *c.High95 > 1 || *c.Low95 > *c.High95) {
		return false
	}
	if c.Pairs == 0 {
		return c.DeltaSeconds == nil && c.DeltaF1 == nil
	}
	if c.DeltaSeconds == nil || math.Abs(*c.DeltaSeconds) > 86400 || c.DeltaF1 == nil || math.Abs(*c.DeltaF1) > 1 {
		return false
	}
	// Each win can add at most one F1 point. Ties add nothing.
	sum := *c.DeltaF1 * float64(c.Pairs)
	return sum <= float64(c.Wins)+1e-9 && -sum <= float64(c.Losses)+1e-9
}

func (m Metrics) validate(restricted bool) error {
	if !slices.Contains(arms, m.arm) || m.Planned < 1 || m.Planned > maxTrials ||
		min(m.Completed, m.Failed, m.Retries, m.Attempts) < 0 ||
		max(m.Completed, m.Failed, m.Retries, m.Attempts) > maxAttempts*m.Planned ||
		m.Completed+m.Failed > m.Planned || m.Attempts > maxAttempts*(m.Completed+m.Failed) ||
		m.Attempts != m.Completed+m.Failed+m.Retries {
		return errors.New("invalid benchmark coverage")
	}
	if m.LimitedMaps < 0 || m.LimitedMaps > m.Attempts || m.LimitedMaps > 0 && (!restricted || !m.Impact) {
		return errors.New("invalid map coverage")
	}
	if m.Completed > 0 && (m.WorkerMin < m.Team || m.WorkerMin > 1000 || m.panel() && m.WorkerMin != m.Team) || m.Completed == 0 && m.WorkerMin != 0 {
		return errors.New("invalid benchmark worker count")
	}
	if min(m.ControlCases, m.FalseAlarms, m.CompleteTwins, m.PassingTwins) < 0 ||
		m.ControlCases > m.Completed || m.FalseAlarms > m.ControlCases ||
		m.PassingTwins > m.CompleteTwins || m.CompleteTwins > min(m.ControlCases, m.Completed-m.ControlCases) {
		return errors.New("invalid benchmark controls")
	}
	var failed int
	for k, n := range m.Failures {
		if !m.arm.validFailure(k, restricted) || n < 1 || n > m.Attempts {
			return errors.New("invalid benchmark failure counter")
		}
		failed += n
	}
	if failed != m.Failed+m.Retries || m.MissingUsage < 0 || m.MissingUsage > failed ||
		min(m.InputTokens, m.OutputTokens) < m.Attempts-m.MissingUsage || int64(max(m.InputTokens, m.OutputTokens)) > int64(m.Attempts)<<30 ||
		min(m.CostUSD, m.ListUSD) < 0 || m.CostUSD > 1e9*float64(failed) || m.ListUSD > 1e9*float64(m.Attempts) {
		return errors.New("invalid benchmark usage")
	}
	if (m.MedianSeconds != nil) != (m.Completed > 0) || (m.P95Seconds != nil) != (m.Completed > 0) ||
		m.MedianSeconds != nil && (*m.MedianSeconds < 0 || *m.P95Seconds < *m.MedianSeconds || *m.P95Seconds > 86400 ||
			m.Completed == 1 && *m.MedianSeconds != *m.P95Seconds) {
		return errors.New("invalid benchmark timings")
	}
	tp, fp, fn := m.TruePositives, m.FalsePositives, m.FalseNegatives
	if min(tp, fp, fn, m.TextMatches, m.Duplicates, m.Unproven, m.PlannedLabels) < 0 ||
		max(tp, fp, fn, m.TextMatches, m.Duplicates, m.Unproven) > maxFindings*m.Completed ||
		m.PlannedLabels > 16*m.Planned || tp+fn > m.PlannedLabels || m.Duplicates > fp ||
		tp+fn < m.Completed-m.ControlCases || tp+fn > 16*(m.Completed-m.ControlCases) || m.PlannedLabels > tp+fn+16*(m.Planned-m.Completed) ||
		tp+fp+m.Unproven > maxFindings*m.Completed ||
		m.TextMatches < tp || m.TextMatches > min(tp+fp, tp+fn) ||
		m.FalseAlarms > fp-m.Duplicates || tp == 0 && m.Duplicates != 0 ||
		m.PassingTwins > min(tp, m.ControlCases-m.FalseAlarms) || m.CompleteTwins-m.PassingTwins > fp+fn {
		return errors.New("invalid benchmark score")
	}
	expected := m
	expected.rates()
	for _, pair := range [][2]*float64{
		{m.Precision, expected.Precision}, {m.Recall, expected.Recall}, {m.RecallFloor, expected.RecallFloor},
		{m.F1, expected.F1}, {m.LocationAccuracy, expected.LocationAccuracy},
		{m.CleanFalseAlarmRate, expected.CleanFalseAlarmRate}, {m.TwinPassRate, expected.TwinPassRate},
	} {
		got, want := pair[0], pair[1]
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			return errors.New("inconsistent benchmark ratio")
		}
	}
	return nil
}

// Each cohort is disjoint. Its additive counters must reconstruct the arm.
// Quantiles are checked individually since medians cannot be added.
func (s Summary) breakdownOK(byID map[string]Metrics) bool {
	groups := map[stratum]map[string]bool{}
	coverage := map[stratum][2]int{}
	sums := map[string]*Metrics{}
	for _, row := range s.Breakdown {
		if row.Metrics.validate(s.Runtime == EvidenceOnlyRuntime) != nil || byID[row.ID].ID == "" ||
			!validStratum(row.Split, row.Suite, row.Language) {
			return false
		}
		key := stratum{row.Split, row.Suite, row.Language}
		planned := [2]int{row.Planned, row.PlannedLabels}
		if groups[key] == nil {
			groups[key] = map[string]bool{}
			coverage[key] = planned
		}
		if groups[key][row.ID] || coverage[key] != planned {
			return false
		}
		groups[key][row.ID] = true
		m := sums[row.ID]
		if m == nil {
			m = &Metrics{Failures: map[string]int{}}
			sums[row.ID] = m
		}
		m.score = m.score.add(row.score)
		m.Planned += row.Planned
		m.PlannedLabels += row.PlannedLabels
		m.Completed += row.Completed
		m.Failed += row.Failed
		m.Retries += row.Retries
		m.ControlCases += row.ControlCases
		m.FalseAlarms += row.FalseAlarms
		m.CompleteTwins += row.CompleteTwins
		m.PassingTwins += row.PassingTwins
		m.MissingUsage += row.MissingUsage
		m.LimitedMaps += row.LimitedMaps
		m.InputTokens += row.InputTokens
		m.OutputTokens += row.OutputTokens
		m.CostUSD += row.CostUSD
		m.ListUSD += row.ListUSD
		if row.Completed > 0 && (m.WorkerMin == 0 || row.WorkerMin < m.WorkerMin) {
			m.WorkerMin = row.WorkerMin
		}
		for code, n := range row.Failures {
			m.Failures[code] += n
		}
	}
	for _, members := range groups {
		if len(members) != len(byID) {
			return false
		}
	}
	near := func(x, y float64) bool { return math.Abs(x-y) <= 1e-9*max(1, math.Abs(x), math.Abs(y)) }
	for id, m := range byID {
		v := sums[id]
		if v == nil || v.score != m.score || v.Planned != m.Planned || v.PlannedLabels != m.PlannedLabels ||
			v.Completed != m.Completed || v.Failed != m.Failed || v.Retries != m.Retries || v.ControlCases != m.ControlCases ||
			v.FalseAlarms != m.FalseAlarms || v.CompleteTwins != m.CompleteTwins || v.PassingTwins != m.PassingTwins ||
			v.MissingUsage != m.MissingUsage || v.LimitedMaps != m.LimitedMaps || v.InputTokens != m.InputTokens || v.OutputTokens != m.OutputTokens ||
			v.WorkerMin != m.WorkerMin || !maps.Equal(v.Failures, m.Failures) || !near(v.CostUSD, m.CostUSD) || !near(v.ListUSD, m.ListUSD) {
			return false
		}
	}
	return true
}
