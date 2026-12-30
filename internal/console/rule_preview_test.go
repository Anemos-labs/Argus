package console

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/policy"
)

func TestRulePreview(t *testing.T) {
	h, cookie := historyHandler(t, nil)
	const path = "/api/rules/preview"
	rules := []policy.Rule{
		{Name: "private-marker", When: "src/**", Require: "tests/*"},
		{Name: "Removed triggers", When: "legacy/**"},
		{Name: "Case matters", When: "Src/**"},
		{Name: "Deleted companions", When: "src/**", Require: "legacy/**"},
		{Name: "Separate files", When: "src/**", Require: "src/**"},
	}
	example := rulePreview{Rules: rules, Changed: []string{"src/private-marker.ts", "tests/cart.ts"}, Removed: []string{"legacy/cart.ts"}}
	data, err := json.Marshal(example)
	if err != nil {
		t.Fatal(err)
	}
	historyCheck(t, h, historyRequest("POST", path, data, nil), 401)
	historyCheck(t, h, historyRequest("GET", path, nil, cookie), 405)
	r := historyRequest("POST", path, data, cookie)
	r.Header.Del("X-Argus")
	historyCheck(t, h, r, 403)
	res := historyCheck(t, h, historyRequest("POST", path, data, cookie), 200)
	var got struct {
		Results []string `json:"results"`
	}
	want := []string{"satisfied", "manual", "unmatched", "missing", "missing"}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || !slices.Equal(got.Results, want) {
		t.Fatalf("preview: %v, %v", got.Results, err)
	}
	for _, bad := range []rulePreview{
		{}, {Rules: rules}, {Changed: example.Changed},
		{Rules: rules, Changed: example.Changed, Removed: example.Changed},
		{Rules: rules, Changed: make([]string, 65)},
		{Rules: []policy.Rule{{Name: "bad", When: "src/**.go"}}, Changed: example.Changed},
		{Rules: []policy.Rule{rules[0], rules[0]}, Changed: example.Changed},
	} {
		b, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		historyCheck(t, h, historyRequest("POST", path, b, cookie), 400)
	}
	for _, bad := range []string{"../private-marker", "/abs", "./file", "dir//name", ".", "foo/", "C:/example", "dir\\x", "a\nb", strings.Repeat("x", 513)} {
		b, err := json.Marshal(rulePreview{Rules: rules, Changed: []string{bad}})
		if err != nil {
			t.Fatal(err)
		}
		historyCheck(t, h, historyRequest("POST", path, b, cookie), 400)
	}
}
