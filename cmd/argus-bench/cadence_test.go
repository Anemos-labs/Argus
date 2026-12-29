package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"strings"
	"testing"
)

func TestBatchFlag(t *testing.T) {
	var help bytes.Buffer
	err := run(t.Context(), []string{"-help"}, io.Discard, &help)
	if !errors.Is(err, flag.ErrHelp) || !strings.Contains(help.String(), "-max-new-trials int") {
		t.Fatal("missing batch limit in CLI help")
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-max-new-trials", "-1", "-report", "-out", t.TempDir()}, "max-new-trials must be nonnegative"},
		{[]string{"-max-new-trials", "1", "-compare", t.TempDir()}, "-compare accepts only"},
		{[]string{"-max-new-trials", "0", "-report", "-out", t.TempDir()}, "results.json"},
		{[]string{"-max-new-trials", "2", "-report", "-out", t.TempDir()}, "results.json"},
	} {
		err := run(t.Context(), test.args, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("wanted %q, got %v", test.want, err)
		}
	}
}
