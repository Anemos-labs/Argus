package policy

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidation(t *testing.T) {
	valid := Rule{Name: "Service tests", When: "service/**", Require: "tests/**/*_test.go"}
	for _, rule := range []Rule{
		valid,
		{Name: strings.Repeat("Ω", MaxNameRunes), When: strings.Repeat("a", MaxPatternBytes)},
		{Name: "Configuration", When: ".github/workflows/*.y?l"},
		{Name: "Schema files", When: "db/**/v[0-9]/*.sql", Require: "docs/**"},
	} {
		if err := rule.Validate(); err != nil {
			t.Errorf("valid rule rejected: %v", err)
		}
	}
	for _, pat := range []string{"", " ", " a", "a ", ".", "./a", "../a", "service/../a", "/a", "a/", "a//b", `a\b`, "C:/a", "[", "x[", "svc/[a-]", "svc/a**", "svc/**x/ok", "svc/***/ok", "x\x00y", "a\nb", "x\u202ey", "\xff", strings.Repeat("a", MaxPatternBytes+1)} {
		r := valid
		r.When = pat
		if err := r.Validate(); err == nil {
			t.Errorf("invalid trigger pattern accepted: %q", pat)
		}
		r.When, r.Require = valid.When, pat
		if err := r.Validate(); pat != "" && err == nil {
			t.Errorf("invalid required pattern accepted: %q", pat)
		}
	}
	for _, name := range []string{"", " x", "x ", "x\ny", "x\u202ey", "\xff", strings.Repeat("x", MaxNameRunes+1)} {
		r := valid
		r.Name = name
		if err := r.Validate(); err == nil {
			t.Errorf("invalid name accepted: %q", name)
		}
	}
	if Validate([]Rule{valid, {Name: "service TESTS", When: "**"}}) == nil {
		t.Error("duplicate name accepted")
	}
	if Validate([]Rule{valid, {Name: "Broken", When: "a**b"}}) == nil {
		t.Error("invalid member accepted in policy")
	}
	if got := EvaluateWithEvidence(nil, []string{"service/a.go"}, nil); got == nil || len(got) > 0 {
		t.Error("empty policy returned a failure or null")
	}
	if Validate(make([]Rule, MaxRules+1)) == nil || Validate(nil) != nil {
		t.Error("invalid policy size handling")
	}
}

func TestRequirements(t *testing.T) {
	rules := []Rule{
		{Name: "Service tests", When: "service/**/*.go", Require: "tests/**/*_test.go"},
		{Name: "Workflow review", When: ".github/workflows/**"},
		{Name: "Schema notes", When: "db/**/v[0-9]/?*.sql", Require: "docs/**"},
	}
	cases := []struct {
		name    string
		changed []string
		want    []string
	}{
		{"empty", nil, nil},
		{"unrelated", []string{"a/service/x.go", "Service/a.go", "service/a.txt", "db/v11/a.sql"}, nil},
		{"direct", []string{"service/a.go"}, []string{"Service tests"}},
		{"nested", []string{"service/x/y/a.go", "tests/x/a.go"}, []string{"Service tests"}},
		{"test outside tree", []string{"service/a.go", "integration/a_test.go"}, []string{"Service tests"}},
		{"root and nested covered", []string{"service/b.go", "tests/a_test.go", "service/pkg/a.go"}, nil},
		{"order independent", []string{"tests/suite/a_test.go", "service/pkg/a.go"}, nil},
		{"manual", []string{".github/workflows/ci.yml", "tests/a_test.go"}, []string{"Workflow review"}},
		{"class and question", []string{"db/sub/v2/β.sql"}, []string{"Schema notes"}},
		{"all failed", []string{"db/v1/a.sql", ".github/workflows/ci.yml", "service/a.go"}, []string{"Service tests", "Workflow review", "Schema notes"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateWithEvidence(rules, tc.changed, tc.changed)
			names := make([]string, 0, len(got))
			for _, f := range got {
				names = append(names, f.Name)
				if f.Path == "" || f.Reason == "" {
					t.Errorf("incomplete failure: %+v", f)
				}
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("failed rules %v, want %v", names, tc.want)
			}
		})
	}
}

func TestDistinctChangedEvidence(t *testing.T) {
	rules := []Rule{{Name: "Tests", When: "**/*.go", Require: "**/*_test.go"}}
	for _, tc := range []struct {
		name              string
		changed, evidence []string
		pass              bool
	}{
		{"single match", []string{"a_test.go"}, []string{"a_test.go"}, false},
		{"duplicate entry", []string{"a_test.go", "a_test.go"}, []string{"a_test.go", "a_test.go"}, false},
		{"absent evidence", []string{"a.go", "a_test.go"}, nil, false},
		{"unchanged test", []string{"a.go"}, []string{"a_test.go"}, false},
		{"deleted test", []string{"a.go", "a_test.go"}, []string{"a.go"}, false},
		{"deleted source", []string{"a.go", "a_test.go"}, []string{"a_test.go"}, true},
		{"test plus unrelated text", []string{"a_test.go", "README.md"}, []string{"a_test.go", "README.md"}, false},
		{"test alone renamed", []string{"a_test.go", "tests/a_test.go"}, nil, false},
		{"two changed tests", []string{"a_test.go", "b_test.go"}, []string{"a_test.go", "b_test.go"}, true},
		{"valid pair reversed", []string{"a_test.go", "a.go"}, []string{"a_test.go"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateWithEvidence(rules, tc.changed, tc.evidence)
			if (len(got) == 0) != tc.pass {
				t.Fatalf("pass=%v, got %+v", tc.pass, got)
			}
		})
	}
}

func TestMoveStillTriggersOldPath(t *testing.T) {
	rules := []Rule{{Name: "Protected files", When: "protected/**"}, {Name: "Tests", When: "protected/**", Require: "tests/**"}}
	// Git supplies a removal and addition for the same blob. Neither path
	// contributes changed text, so the move cannot count as test evidence.
	changed := []string{"protected/access.go", "tests/access.go"}
	got := EvaluateWithEvidence(rules, changed, nil)
	if len(got) != 2 || got[0].Path != "protected/access.go" || !strings.Contains(got[0].Reason, "manual review") {
		t.Fatalf("move bypassed review: %+v", got)
	}
	got = EvaluateWithEvidence(rules, append(changed, "tests/extra.go"), []string{"tests/extra.go"})
	if len(got) != 1 || got[0].Name != "Protected files" {
		t.Fatalf("separate added test was ignored: %+v", got)
	}
}

func TestBoundedDeterministicOutput(t *testing.T) {
	rules := make([]Rule, MaxRules)
	for i := range rules {
		rules[i] = Rule{Name: fmt.Sprintf("Manual %d", i), When: "**"}
	}
	files := []string{"z", "a\n" + strings.Repeat("Ω", 1000), "b"}
	a := EvaluateWithEvidence(rules, files, files)
	slices.Reverse(files)
	b := EvaluateWithEvidence(rules, files, files)
	if len(a) != MaxRules || !slices.Equal(a, b) {
		t.Fatal("output depends on input path order or exceeds one record per rule")
	}
	for _, f := range a {
		if !utf8.ValidString(f.Path) || len(f.Path) > 512 || !strings.HasPrefix(f.Path, "a") || strings.IndexFunc(f.Path, control) >= 0 {
			t.Error("invalid display path")
		}
	}
	for _, invalid := range []string{"", "/", "../file", "a//b", ".", "a\x00b", "\xff", strings.Repeat("x", 4097)} {
		if got := EvaluateWithEvidence(rules, []string{invalid}, nil); len(got) != 1 || got[0].Name != "Manual review" {
			t.Errorf("invalid path did not fail closed: %+v", got)
		}
	}
	if got := EvaluateWithEvidence(append(rules, Rule{}), nil, nil); len(got) != 1 || got[0].Name != "Invalid review policy" {
		t.Error("invalid policy did not fail closed")
	}
	encoded, err := json.Marshal(EvaluateWithEvidence(nil, nil, nil))
	if err != nil || string(encoded) != "[]" {
		t.Fatal("empty policy must produce an empty JSON list")
	}
}

// Check the iterative ** matcher against direct, exhaustive expansion for
// short patterns. This includes repeated stars and ambiguous prefix matches.
func TestGlobstarReference(t *testing.T) {
	var reference func([]string, []string) bool
	reference = func(p, s []string) bool {
		if len(p) == 0 {
			return len(s) == 0
		}
		if p[0] == "**" {
			return reference(p[1:], s) || len(s) > 0 && reference(p, s[1:])
		}
		if len(s) == 0 {
			return false
		}
		ok, _ := path.Match(p[0], s[0])
		return ok && reference(p[1:], s[1:])
	}
	sequences := func(options []string) [][]string {
		out := [][]string{{}}
		for i := 0; i < len(out); i++ {
			if len(out[i]) == 4 {
				continue
			}
			for _, word := range options {
				out = append(out, append(slices.Clone(out[i]), word))
			}
		}
		return out
	}
	files := sequences([]string{"a", "b", "xy"})
	for _, pattern := range sequences([]string{"a", "b", "?", "*", "**", "x*"}) {
		g := compile(strings.Join(pattern, "/"))
		for _, file := range files {
			got := g.matches(file)
			want := reference(pattern, file)
			if got != want {
				t.Fatalf("pattern %v on %v: got %v, want %v", pattern, file, got, want)
			}
		}
	}
}

func BenchmarkEvaluate(b *testing.B) {
	rules := make([]Rule, MaxRules)
	for i := range rules {
		rules[i] = Rule{Name: fmt.Sprintf("Module %d", i), When: fmt.Sprintf("svc/%d/**", i), Require: fmt.Sprintf("tests/%d/**", i)}
	}
	changed := make([]string, 256)
	for i := range changed {
		changed[i] = fmt.Sprintf("svc/%d/pkg/file%d.go", i%MaxRules, i)
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(EvaluateWithEvidence(rules, changed, changed)) != MaxRules {
			b.Fatal("incomplete evaluation")
		}
	}
}

func TestEvidencePairsExhaustive(t *testing.T) {
	// A source, a test, a source-side test, and an unrelated file cover all
	// four combinations of trigger and requirement membership.
	files := []string{"service/a.go", "tests/a_test.go", "service/b_test.go", "docs/readme"}
	rule := Rule{Name: "Tests", When: "service/**", Require: "**/*_test.go"}
	for changed := range 1 << len(files) {
		for eligible := range 1 << len(files) {
			var paths, evidence []string
			var triggered, paired bool
			for i, f := range files {
				if changed&(1<<i) != 0 {
					paths = append(paths, f)
				}
				if eligible&(1<<i) != 0 {
					evidence = append(evidence, f)
				}
			}
			for _, touched := range paths {
				if !strings.HasPrefix(touched, "service/") {
					continue
				}
				triggered = true
				for _, other := range paths {
					if other != touched && strings.HasSuffix(other, "_test.go") && slices.Contains(evidence, other) {
						paired = true
					}
				}
			}
			want := triggered && !paired
			if got := len(EvaluateWithEvidence([]Rule{rule}, paths, evidence)) > 0; got != want {
				t.Fatalf("changed=%v eligible=%v failure=%v want=%v", paths, evidence, got, want)
			}
		}
	}
}
