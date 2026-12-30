package console

import (
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/anemos-labs/argus/internal/policy"
)

type rulePreview struct {
	Rules   []policy.Rule `json:"rules"`
	Changed []string      `json:"changed"`
	Removed []string      `json:"removed"`
}

// Work only on the supplied example. No project, filesystem, provider or
// GitHub access is needed. Return one result code per rule, in form order.
func previewRules(w http.ResponseWriter, r *http.Request) {
	var input rulePreview
	if !body(w, r, &input) {
		return
	}
	if len(input.Rules) == 0 {
		reject(w, 400, "Add a path rule first.")
		return
	}
	if err := policy.Validate(input.Rules); err != nil {
		reject(w, 400, "Check your rules. "+err.Error()+".")
		return
	}
	paths := slices.Concat(input.Changed, input.Removed)
	if len(paths) == 0 || len(paths) > 64 {
		reject(w, 400, "Enter 1–64 sample paths.")
		return
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if len(path) > 512 || !fs.ValidPath(path) || path == "." || strings.TrimSpace(path) != path ||
			strings.Contains(path, `\`) || strings.IndexFunc(path, unicode.IsControl) >= 0 || (len(path) >= 3 && path[1:3] == ":/") {
			reject(w, 400, "Use repository-relative paths up to 512 bytes with forward slashes.")
			return
		}
		if seen[path] {
			reject(w, 400, "List each sample path only once, either as changed or removed.")
			return
		}
		seen[path] = true
	}

	// The regular evaluator reports unmet rules only. A second pass without
	// companion files distinguishes a satisfied rule from a skipped one.
	failed := make(map[string]bool)
	for _, failure := range policy.EvaluateWithEvidence(input.Rules, paths, input.Changed) {
		failed[failure.Name] = true
	}
	triggered := make(map[string]bool)
	for _, failure := range policy.EvaluateWithEvidence(input.Rules, paths, nil) {
		triggered[failure.Name] = true
	}
	results := make([]string, len(input.Rules))
	for i, rule := range input.Rules {
		switch {
		case !triggered[rule.Name]:
			results[i] = "unmatched"
		case rule.Require == "":
			results[i] = "manual"
		case failed[rule.Name]:
			results[i] = "missing"
		default:
			results[i] = "satisfied"
		}
	}
	response(w, 200, map[string][]string{"results": results})
}
