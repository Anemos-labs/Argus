package main

import (
	"bytes"
	"errors"
	"flag"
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
