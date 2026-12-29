// Package policy evaluates repository-administered pull request requirements.
// It matches paths only. It never opens files, invokes commands or infers the
// meaning of a change.
package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxRules        = 16
	MaxNameRunes    = 80
	MaxPatternBytes = 256
)

// Rule requires a separate changed file matching Require whenever When matches
// a changed path. An empty Require requests manual review.
type Rule struct {
	Name    string `json:"name"`
	When    string `json:"when"`
	Require string `json:"require"`
}

// Failure contains plain text. Escape it for the destination when rendering.
type Failure struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

func control(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}

func validText(s string) bool {
	return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s && strings.IndexFunc(s, control) < 0
}

// Validate rejects ambiguous or invalid configuration before it is saved.
func (r Rule) Validate() error {
	if len(r.Name) > utf8.UTFMax*MaxNameRunes || !validText(r.Name) || utf8.RuneCountInString(r.Name) > MaxNameRunes {
		return errors.New("rule names must be 1 to 80 characters without surrounding whitespace or control characters")
	}
	if err := validatePattern(r.When); err != nil {
		return fmt.Errorf("trigger pattern must %w", err)
	}
	if r.Require != "" {
		if err := validatePattern(r.Require); err != nil {
			return fmt.Errorf("required pattern must %w", err)
		}
	}
	return nil
}

// Validate checks the whole policy including rule count and unique names.
func Validate(rules []Rule) error {
	if len(rules) > MaxRules {
		return fmt.Errorf("a project can have at most %d rules", MaxRules)
	}
	for i, rule := range rules {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("rule %d is invalid (%w)", i+1, err)
		}
		for _, earlier := range rules[:i] {
			if strings.EqualFold(rule.Name, earlier.Name) {
				return fmt.Errorf("rule %d needs a unique name", i+1)
			}
		}
	}
	return nil
}

func validatePattern(s string) error {
	if len(s) > MaxPatternBytes || !validText(s) || !fs.ValidPath(s) || s == "." || strings.Contains(s, `\`) || (len(s) >= 3 && s[1:3] == ":/") {
		return errors.New("be a repository-relative glob of 1 to 256 bytes using forward slashes")
	}
	for part := range strings.SplitSeq(s, "/") {
		if part != "**" && strings.Contains(part, "**") {
			return errors.New("use ** as an entire path component")
		}
		if _, err := path.Match(part, ""); err != nil {
			return errors.New("use valid glob syntax")
		}
	}
	return nil
}

// glob uses path.Match within each component. Only a whole ** component can
// span slashes. Retry the most recent ** from the next component on mismatch.
// This needs constant stack space even with many consecutive wildcards.
type glob []component

type component struct {
	text    string
	literal bool
}

// Most components are literal directory names. Decide that once per rule
// rather than repeatedly parsing the pattern for every changed path.
func compile(pattern string) glob {
	if pattern == "" {
		return nil
	}
	g := make(glob, 0, 1+strings.Count(pattern, "/"))
	for part := range strings.SplitSeq(pattern, "/") {
		g = append(g, component{text: part, literal: !strings.ContainsAny(part, "*?[")})
	}
	return g
}

func (g glob) matches(parts []string) bool {
	i, j, star, retry := 0, 0, -1, 0
	for j < len(parts) {
		if i < len(g) && g[i].text == "**" {
			star, retry = i, j
			i++
			continue
		}
		if i < len(g) && g[i].matches(parts[j]) {
			i++
			j++
			continue
		}
		if star < 0 {
			return false
		}
		retry++
		i, j = star+1, retry
	}
	for i < len(g) && g[i].text == "**" {
		i++
	}
	return i == len(g)
}

func (c component) matches(name string) bool {
	if c.literal {
		return c.text == name
	}
	ok, _ := path.Match(c.text, name)
	return ok
}

type check struct {
	rule               Rule
	when, require      glob
	path               string // lexicographically first trigger
	first              string // first matching file, in either role
	evidence, distinct bool
}

func (c *check) record(file string, parts []string, eligible bool) {
	if c.path != "" && c.evidence && c.distinct {
		return
	}
	trigger := c.when.matches(parts)
	proof := eligible && c.require != nil && c.require.matches(parts)
	if !trigger && !proof {
		return
	}
	if trigger && (c.path == "" || file < c.path) {
		c.path = file
	}
	// One file may match both patterns. Requiring two distinct files in
	// their union, with both roles present, prevents self-satisfaction.
	if c.first == "" {
		c.first = file
	}
	c.distinct = c.distinct || file != c.first
	c.evidence = c.evidence || proof
}

// Evaluate treats every supplied change as eligible evidence. If files were
// removed, use EvaluateWithEvidence and exclude those paths from evidence.
func Evaluate(rules []Rule, changed []string) []Failure {
	return evaluate(rules, changed, nil)
}

// EvaluateWithEvidence intersects evidence with changed. Include deletions
// and old names in changed so moving a file cannot bypass a manual check.
func EvaluateWithEvidence(rules []Rule, changed, evidence []string) []Failure {
	if len(rules) == 0 {
		return []Failure{}
	}
	allowed := make(map[string]bool, len(evidence))
	for _, p := range evidence {
		allowed[p] = true
	}
	return evaluate(rules, changed, allowed)
}

func evaluate(rules []Rule, changed []string, allowed map[string]bool) []Failure {
	if err := Validate(rules); err != nil {
		return []Failure{{Name: "Invalid review policy", Reason: err.Error()}}
	}
	out := []Failure{}
	if len(rules) == 0 {
		return out
	}
	checks := make([]check, len(rules))
	for i, r := range rules {
		checks[i] = check{rule: r, when: compile(r.When), require: compile(r.Require)}
	}
	parts := make([]string, 0, 8)
	for _, file := range changed {
		if len(file) > 4096 || file == "." || !fs.ValidPath(file) || strings.ContainsRune(file, 0) {
			return []Failure{{Name: "Manual review", Reason: "The changed file list contains an invalid path."}}
		}
		parts = parts[:0]
		for part := range strings.SplitSeq(file, "/") {
			parts = append(parts, part)
		}
		eligible := allowed == nil || allowed[file]
		for i := range checks {
			checks[i].record(file, parts, eligible)
		}
	}
	for _, c := range checks {
		if c.path == "" || c.evidence && c.distinct {
			continue
		}
		reason := "This path requires manual review."
		if c.rule.Require != "" {
			reason = fmt.Sprintf("Include a different changed file matching %q.", c.rule.Require)
		}
		display := strings.Map(func(r rune) rune {
			if control(r) {
				return unicode.ReplacementChar
			}
			return r
		}, c.path)
		if len(display) > 512 {
			display = strings.ToValidUTF8(display[:509], "") + "…"
		}
		out = append(out, Failure{Name: c.rule.Name, Path: display, Reason: reason})
	}
	return out
}
