package review

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/briefing"
)

const (
	panelEvidenceGuide = `Assess each changed file separately. Compare the same supported case at the merge base and HEAD. The numbered change may itself establish the relevant behavior. Use optional records to trace surrounding logic and requirements. Treat clipped records as prefixes and the map as a hint.
List each assessed changed file once in checked, including files with no finding. Use the path from its changed record or the diff header, removing the header's a/ or b/ prefix and ignoring /dev/null. Supporting files alone do not establish coverage. Omit files with insufficient evidence. If no file can be assessed, abstain by leaving checked empty. An abstention leaves the review incomplete.
`
	panelExcerptHeader = "Optional records from line 1. Revision defaults to HEAD. The value both means identical complete text at the merge base and HEAD.\n"
	// Match the existing briefing limits across the combined record set.
	maxPanelRecords = 48
	maxPanelRecord  = 4096
)

func evidenceRecords(pack briefing.Pack) (string, error) {
	if pack.Context == "" {
		return "", nil
	}
	// The ordinary briefing header asks for verification in a checkout.
	_, body, ok := strings.Cut(pack.Context, "\n")
	if !ok || len(pack.Context) > briefing.DefaultBytes || !strings.HasSuffix(body, "\n") {
		return "", ErrEvidenceData
	}
	return body, nil
}

type evidenceRecord struct {
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Text     string `json:"text"`
	Clipped  bool   `json:"clipped,omitempty"`
	Revision string `json:"revision,omitempty"`
}

// Only briefing.Build may supply these records. It checks the path, mode and
// entire bounded blob before rendering. Check the rendered path against the
// pack's independent path list before using it for a second object read.
func evidenceRows(paths []string, body string) ([]evidenceRecord, error) {
	if len(paths) > maxPanelRecords || len(body) > briefing.DefaultBytes {
		return nil, ErrEvidenceData
	}
	rows := make([]evidenceRecord, 0, len(paths))
	for line := range strings.Lines(body) {
		var row evidenceRecord
		if len(rows) >= len(paths) || len(line) > maxPanelRecord || json.Unmarshal([]byte(line), &row) != nil ||
			row.Path != paths[len(rows)] || row.Path == "" || row.Text == "" || row.Revision != "" ||
			(row.Kind != "changed" && row.Kind != "requirements" && row.Kind != "mapped") {
			return nil, ErrEvidenceData
		}
		rows = append(rows, row)
	}
	if len(paths) != len(rows) {
		return nil, ErrEvidenceData
	}
	return rows, nil
}

// The comparison base is the exact merge base passed to changes.Read. The
// target branch tip used to build the impact map can be a different commit.
func panelExcerpts(ctx context.Context, src, base string, changed []string, pack briefing.Pack, records string) (string, error) {
	head, err := evidenceRows(pack.Paths, records)
	if err != nil {
		return "", err
	}
	var selected []string
	for _, row := range head {
		if row.Kind == "changed" && !row.Clipped && slices.Contains(changed, row.Path) {
			selected = append(selected, row.Path)
		}
	}
	if len(selected) == 0 {
		return panelExcerptHeader + records, nil
	}
	prior, err := briefing.Build(ctx, briefing.Request{
		Dir: src, Head: base, Changed: selected, MaxBytes: briefing.DefaultBytes,
	})
	if err != nil {
		return "", ErrEvidenceData
	}
	body, err := evidenceRecords(prior)
	if err != nil {
		return "", err
	}
	before, err := evidenceRows(prior.Paths, body)
	if err != nil {
		return "", err
	}
	return pairEvidence(head, before, selected)
}

func pairEvidence(head, before []evidenceRecord, selected []string) (string, error) {
	// Retain the entire HEAD pack before spending any space on annotations
	// or the second revision. Output order follows the original briefing.
	lines := make([]string, 0, len(head))
	room := briefing.DefaultBytes - len(panelExcerptHeader)
	for _, row := range head {
		data, err := json.Marshal(row)
		if err != nil || len(data)+1 > maxPanelRecord || len(data)+1 > room {
			return "", ErrEvidenceData
		}
		lines = append(lines, string(data)+"\n")
		room -= len(data) + 1
	}
	byPath := make(map[string]evidenceRecord, len(before))
	for _, row := range before {
		if !row.Clipped && !sensitive.MatchString(row.Text) && !sensitive.MatchString(row.Path) {
			byPath[row.Path] = row
		}
	}
	for i, row := range head {
		old, ok := byPath[row.Path]
		if !ok || row.Clipped || old.Kind != row.Kind {
			continue
		}
		switch {
		case row.Kind == "requirements" && old.Text == row.Text:
			old.Revision = "both"
		case row.Kind == "changed" && slices.Contains(selected, row.Path) && old.Text != row.Text && len(lines) < maxPanelRecords:
			old.Revision = "merge_base"
		default:
			continue
		}
		data, err := json.Marshal(old)
		if err != nil || len(data)+1 > maxPanelRecord {
			continue
		}
		cost := len(data) + 1
		if old.Revision == "both" {
			cost -= len(lines[i])
		}
		if cost > room {
			continue
		}
		if old.Revision == "both" {
			lines[i] = string(data) + "\n"
		} else {
			lines = append(lines, string(data)+"\n")
		}
		room -= cost
	}
	return panelExcerptHeader + strings.Join(lines, ""), nil
}

// Reserve the maximum proposed evidence and space for the coordinator or
// assignment wrapper before any worker starts. boundedGoal still checks each
// exact prompt, including the actual serialized claims after arbitration.
func panelEvidenceFits(cfg Config, source string) bool {
	const maxClaimsBytes, wrapperReserve = 32 << 10, 1 << 10
	return utf8.ValidString(source) && !strings.ContainsRune(source, 0) &&
		len(source)+len(panelInstructions(cfg))+maxClaimsBytes+wrapperReserve <= maxEvidencePrompt
}
