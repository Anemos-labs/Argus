package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIValidationAndHelpAreOffline(t *testing.T) {
	hidden := filepath.Join(t.TempDir(), "unavailable")
	t.Setenv("REVIEWER_WORK", hidden)
	t.Setenv("REVIEWER_CHATGPT_FILE", hidden)
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{"-help"}, &stdout, &stderr)
	if !errors.Is(err, flag.ErrHelp) || !strings.Contains(stderr.String(), "Validation") && !strings.Contains(stderr.String(), "validates") || strings.Contains(stderr.String(), hidden) {
		t.Fatal("unexpected help", err)
	}
	for _, description := range []string{"F panel with calibrated wording", "G panel with balanced map", "H panel with both"} {
		if !strings.Contains(stderr.String(), description) {
			t.Fatal("missing configuration help", description)
		}
	}
	stderr.Reset()
	err = run(t.Context(), []string{"-corpus", "../../benchmarks/fixtures", "-configs", "B,D", "-limit", "2", "-sleipnir", "missing-test-binary", "-out", hidden}, &stdout, &stderr)
	if err != nil || !strings.Contains(stdout.String(), "4 planned reviews") || !strings.Contains(stdout.String(), "Validation only") || stderr.Len() != 0 {
		t.Fatalf("%v %s %s", err, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(hidden); !os.IsNotExist(err) {
		t.Fatal("validation should write no state")
	}
}

func TestCLIInvalidOptions(t *testing.T) {
	for _, args := range [][]string{
		{"-compare", "before", "-live"}, {"-compare", "before", "-configs", "A"}, {"-json"}, {"-live", "-report"}, {"-unknown"}, {"unrecognized"}, {"-min-f1", "0.8"}, {"-parallel", "20"}, {"-repeat", "0"}, {"-budget-usd", "NaN"},
	} {
		var stdout, stderr bytes.Buffer
		if err := run(t.Context(), args, &stdout, &stderr); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

// This frozen counter schema exercises the real CLI across prompt and
// protocol revisions. It never contacts a model or requires fixture files.
func TestCompareCLI(t *testing.T) {
	write := func(label, assessment string) string {
		dir := t.TempDir()
		samples := fmt.Sprintf(`[{"id":"case-1","pair":"postcard","suite":"policy","split":"dev","language":"python","expected":0,"digest":"%s","image":"python:3.13-bookworm"}]`, strings.Repeat(label, 64))
		study := fmt.Sprintf(`{
			"plan":{"assessment":"%s","protocol":"argus-bench/v0","model":"chatgpt/gpt-6.3-astra","effort":"medium",
			"sleipnir_version":"v1.22.2","corpus":"%x","arms":[{"id":"B","depth":"standard","team":8,"impact":false}],
			"samples":%s,"repeat":1,"budget_usd":4,"timeout_ns":1200000000000},
			"trials":{"B/case-1/1":[{"workers":8,"steps":1,"input_tokens":100,"output_tokens":20,
			"plan":true,"started_at":"2026-01-01T00:00:00Z","seconds":10,"usage_known":true}]}
		}`, assessment, sha256.Sum256([]byte(samples)), samples)
		if err := os.WriteFile(filepath.Join(dir, "results.json"), []byte(study), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	before := write("a", "argus-readonly/v0")
	after := write("a", "argus-readonly/v1")
	mismatch := write("b", "argus-readonly/v1")
	args := []string{"-compare", before, "-out", after}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), args, &stdout, &stderr); err != nil || !strings.Contains(stdout.String(), "Matched completed reviews") {
		t.Fatalf("comparison failed: %v %s", err, stderr.String())
	}
	stdout.Reset()
	if err := run(t.Context(), append(args, "-json"), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Compatible, Complete bool
		Changes              []string
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil || !report.Compatible || !report.Complete || len(report.Changes) != 1 || report.Changes[0] != "assessment" {
		t.Fatalf("unexpected JSON %s", stdout.String())
	}
	stdout.Reset()
	if err := run(t.Context(), []string{"-compare", before, "-out", mismatch}, &stdout, &stderr); err == nil || !strings.Contains(stdout.String(), "Incompatible studies") {
		t.Fatal("mismatched labels must not produce deltas")
	}
}

func TestCLIExplicitPanelValidation(t *testing.T) {
	for _, tc := range []struct{ configs, expected string }{
		{"", "6 planned reviews"},
		{"E", "2 planned reviews"},
		{"D,E", "4 planned reviews"},
		{"A,B,C,D,E", "10 planned reviews"},
		{"F", "2 planned reviews"},
		{"G", "2 planned reviews"},
		{"H", "2 planned reviews"},
		{"E,F,G,H", "8 planned reviews"},
		{"A,B,C,D,E,F,G,H", "16 planned reviews"},
	} {
		args := []string{"-corpus", "../../benchmarks/fixtures", "-sleipnir", "unavailable", "-limit", "2"}
		if tc.configs != "" {
			args = append(args, "-configs", tc.configs)
		}
		var stdout, stderr bytes.Buffer
		err := run(t.Context(), args, &stdout, &stderr)
		if err != nil || !strings.Contains(stdout.String(), tc.expected) || !strings.Contains(stdout.String(), "Validation only") {
			t.Fatalf("offline plan %q failed: %s %v", tc.configs, stdout.String(), err)
		}
	}
}

func TestFileOnlyFlagIsExplicit(t *testing.T) {
	t.Setenv("REVIEWER_FILE_ONLY", "true")
	for _, tc := range []struct {
		args     []string
		expected string
		invalid  bool
	}{
		{nil, "Worker runtime · Docker", false},
		{[]string{"-file-only"}, "Worker runtime · file-only", false},
		{[]string{"-file-only", "-sleipnir", "/usr/local/bin/sleipnir"}, "Worker runtime · file-only", false},
		{[]string{"-file-only", "-image", "node:22"}, "Docker image", true},
		{[]string{"-file-only", "-sleipnir", "/other/cli"}, "pinned", true},
	} {
		var stdout, stderr bytes.Buffer
		args := []string{"-corpus", "../../benchmarks/fixtures", "-configs", "D,E", "-limit", "2"}
		err := run(t.Context(), append(args, tc.args...), &stdout, &stderr)
		if tc.invalid {
			if err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Fatal("wrong override validation", err)
			}
		} else if err != nil || !strings.Contains(stdout.String(), tc.expected) || !strings.Contains(stdout.String(), "Validation only") {
			t.Fatal("incorrect offline runtime", err, stdout.String())
		}
	}
}

func TestRestrictedFlagIsExplicit(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		valid bool
	}{
		{[]string{"-restricted"}, false},
		{[]string{"-restricted", "-file-only", "-image", "node:22"}, false},
		{[]string{"-restricted", "-file-only", "-sleipnir", "different"}, false},
		{[]string{"-restricted", "-file-only"}, true},
	} {
		var stdout, stderr bytes.Buffer
		args := []string{"-corpus", "../../benchmarks/fixtures", "-configs", "A,B,C,D,E", "-limit", "2"}
		err := run(t.Context(), append(args, tc.args...), &stdout, &stderr)
		if !tc.valid {
			if err == nil {
				t.Fatal("conflicting options accepted", tc.args)
			}
			continue
		}
		if err != nil || !strings.Contains(stdout.String(), "evidence-only") || !strings.Contains(stdout.String(), "10 planned reviews") || !strings.Contains(stdout.String(), "Validation only") {
			t.Fatal("restricted validation drifted", err, stdout.String())
		}
	}
}
