package modelcatalog

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/harness"
)

func textRow(id string) map[string]any {
	return map[string]any{
		"id": id, "name": "Sample  Text ", "endpoint_count": 1,
		"endpoints": []string{"/api/v1/chat/completions", "/api/v1/messages"},
		"architecture": map[string]any{
			"input_modalities":  []string{"image", "text"},
			"output_modalities": []string{"text"},
		},
	}
}

func encodePage(t *testing.T, rows []map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"data": rows, "total_count": len(rows)})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOnlyCompatibleLiveTextChatModels(t *testing.T) {
	a := textRow("sample-a/model-1.2")
	a["supported_parameters"] = []string{"top_p", "tools"}
	a["context_length"] = 128000
	a["description"] = "do not expose description"
	a["links"] = map[string]any{"details": "https://other.invalid/untrusted"}
	a["top_provider"] = map[string]any{"context_length": 4096}
	b := textRow("sample-b/model")
	b["name"] = "<img src='untrusted'>"
	b["supported_parameters"] = []string{"tool_choice"}
	b["context_length"] = -1
	c := textRow("sample-c/model")
	c["supported_parameters"] = nil
	offline := textRow("sample/offline")
	offline["endpoint_count"] = 0
	unreported := textRow("sample/unreported")
	delete(unreported, "endpoint_count")
	media := textRow("sample/media")
	media["architecture"].(map[string]any)["output_modalities"] = []string{"video"}
	speech := textRow("sample/audio")
	speech["architecture"].(map[string]any)["input_modalities"] = []string{"audio"}
	completions := textRow("sample/plain")
	completions["endpoints"] = []string{"/api/v1/completions", "/api/v1/responses"}
	routed := textRow("sample/redirected")
	routed["endpoints"] = []string{"https://other.invalid/api/v1/chat/completions"}
	rows := []map[string]any{c, offline, b, unreported, media, speech, completions, routed, a, a}
	for _, bad := range []string{"sample/model=unexpected", "bad", "hidden/../model", "sample/model:custom", "http://service.invalid"} {
		rows = append(rows, textRow(bad))
	}
	s, err := decode(encodePage(t, rows))
	if err != nil || s.Truncated || len(s.Models) != 3 {
		t.Fatalf("unexpected selection %+v %v", s, err)
	}
	for i, want := range []string{"heimdallm/sample-a/model-1.2", "heimdallm/sample-b/model", "heimdallm/sample-c/model"} {
		if id := s.Models[i].ID; id != want || harness.ValidateModels([]string{id}) != nil {
			t.Fatal("incompatible model ID or non-deterministic ordering")
		}
	}
	if m := s.Models[0]; m.Title != "Sample Text" || m.ContextWindow != 128000 || m.Tools == nil || !*m.Tools {
		t.Fatal("lost a provider declaration")
	}
	if m := s.Models[1]; m.Title != "sample-b/model" || m.ContextWindow != 0 || m.Tools == nil || *m.Tools {
		t.Fatal("unexpected capability or title")
	}
	if m := s.Models[2]; m.ContextWindow != 0 || m.Tools != nil {
		t.Fatal("missing declarations were treated as known")
	}
	data, err := json.Marshal(s.Models)
	if err != nil || strings.Contains(string(data), "untrusted") || strings.Contains(string(data), "do not expose") ||
		strings.Count(string(data), `"contextWindow"`) != 1 || strings.Count(string(data), `"tools"`) != 2 {
		t.Fatal("exposed unnecessary metadata or lost tri-state fields")
	}
}

func TestBoundedTitle(t *testing.T) {
	for _, s := range []string{"", "   ", "<script>", "a\x00b", "a\nb", "\u202eword", "https://other.invalid"} {
		if title(s, "safe/name") != "safe/name" {
			t.Fatal("invalid title did not fall back to ID")
		}
	}
	got := title(strings.Repeat("盾", 140), "fallback")
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != maxTitle || !strings.HasSuffix(got, "…") {
		t.Fatal("invalid title clipping")
	}
}

func TestBoundedRowsAndIncompleteListings(t *testing.T) {
	rows := make([]map[string]any, maxModels+1)
	for i := range rows {
		rows[i] = textRow(fmt.Sprintf("sample/m-%04d", i))
	}
	s, err := decode(encodePage(t, rows))
	if err != nil || len(s.Models) != maxModels || !s.Truncated {
		t.Fatal("model limit was not enforced")
	}
	huge := textRow("sample/metadata")
	huge["description"] = strings.Repeat("q", maxRowBytes)
	s, err = decode(encodePage(t, []map[string]any{huge, textRow("sample/normal")}))
	if err != nil || len(s.Models) != 1 || s.Models[0].ID != "heimdallm/sample/normal" || !s.Truncated {
		t.Fatal("oversize row was not skipped")
	}
	s, err = decode([]byte(`{"data":[` + strings.Repeat(`{"id":"sample/inactive"},`, maxSourceRows) + `{"id":"sample/last"}]}`))
	if err != nil || len(s.Models) != 0 || !s.Truncated {
		t.Fatal("input row cap was not enforced")
	}
	for _, fragment := range []string{`"total_count":2`, `"links":{"next":"https://other.invalid"}`} {
		s, err = decode([]byte(`{"data":[],` + fragment + `}`))
		if err != nil || !s.Truncated {
			t.Fatal("partial list labeled complete")
		}
	}
}

func TestMalformedEnvelopes(t *testing.T) {
	for _, data := range []string{
		"", "{}", "null", "[]", `{"data":null}`, `{"data":{}}`, `{"data":[],"total_count":-1}`,
		`{"data":[null,false,{}]}`, `{"data":[]}{}`, `{"data":[{"id":"sample/m","endpoint_count":"one"}]}`,
		"{\"data\":[\"\xff\"]}",
	} {
		if _, err := decode([]byte(data)); err != ErrUnavailable {
			t.Fatal("malformed response accepted")
		}
	}
}
