package modelcatalog

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/harness"
)

const (
	maxSourceRows = 4096
	maxModels     = 1000
	maxRowBytes   = 128 << 10
	maxTitle      = 96
)

type row struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	ContextLength       int      `json:"context_length"`
	EndpointCount       int      `json:"endpoint_count"`
	Endpoints           []string `json:"endpoints"`
	SupportedParameters []string `json:"supported_parameters"`
	Architecture        struct {
		Inputs  []string `json:"input_modalities"`
		Outputs []string `json:"output_modalities"`
	} `json:"architecture"`
}

// The public endpoint returns the full set without limit or offset. Refuse to
// follow provider-supplied links and indicate any incomplete listing instead.
func decode(body []byte) (Snapshot, error) {
	var page struct {
		Data       json.RawMessage `json:"data"`
		TotalCount int             `json:"total_count"`
		Links      struct {
			Next *string `json:"next"`
		} `json:"links"`
	}
	if !utf8.Valid(body) || json.Unmarshal(body, &page) != nil || page.TotalCount < 0 {
		return Snapshot{}, ErrUnavailable
	}
	rows := json.NewDecoder(bytes.NewReader(page.Data))
	if token, err := rows.Token(); err != nil || token != json.Delim('[') {
		return Snapshot{}, ErrUnavailable
	}
	s := Snapshot{Models: []Model{}, Truncated: page.Links.Next != nil}
	seen := make(map[string]bool)
	count, valid := 0, 0
	for rows.More() {
		if count >= maxSourceRows || len(s.Models) >= maxModels {
			s.Truncated = true
			break
		}
		count++
		var data json.RawMessage
		if rows.Decode(&data) != nil {
			return Snapshot{}, ErrUnavailable
		}
		var r row
		if len(data) > maxRowBytes || json.Unmarshal(data, &r) != nil || r.ID == "" {
			s.Truncated = true
			continue
		}
		valid++
		id := "heimdallm/" + r.ID
		if r.EndpointCount <= 0 || !slices.Contains(r.Endpoints, "/api/v1/chat/completions") ||
			!slices.Contains(r.Architecture.Inputs, "text") || !slices.Contains(r.Architecture.Outputs, "text") ||
			harness.ValidateModels([]string{id}) != nil || seen[id] {
			continue
		}
		seen[id] = true
		m := Model{ID: id, Title: title(r.Name, r.ID)}
		if r.ContextLength > 0 && r.ContextLength <= 1<<31-1 {
			m.ContextWindow = r.ContextLength
		}
		if r.SupportedParameters != nil {
			tools := slices.Contains(r.SupportedParameters, "tools")
			m.Tools = &tools
		}
		s.Models = append(s.Models, m)
	}
	if count > 0 && valid == 0 {
		return Snapshot{}, ErrUnavailable
	}
	s.Truncated = s.Truncated || count < page.TotalCount
	slices.SortFunc(s.Models, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	return s, nil
}

// Preserve human-readable names but reject control characters, bidi format
// markers, markup and URLs. The ID is always shown separately for selection.
func title(name, fallback string) string {
	if name == "" || strings.ContainsAny(name, "<>") || strings.Contains(name, "://") ||
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) || r == utf8.RuneError }) >= 0 {
		name = fallback
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = fallback
	}
	if utf8.RuneCountInString(name) > maxTitle {
		return string([]rune(name)[:maxTitle-1]) + "…"
	}
	return name
}
