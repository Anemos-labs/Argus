package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/benchmeta"
	"github.com/anemos-labs/argus/internal/benchmeta/testdata/synthetic"
)

func TestCLIFormatsAndReadOnly(t *testing.T) {
	first := synthetic.New("alpha", 3, 1, "B", "D")
	second := synthetic.New("beta", 3, 1, "B", "D")
	first.Miss("B", 0, 1)
	left, right := first.Write(t), second.Write(t)
	read := func(dir string) []byte {
		t.Helper()
		names, err := os.ReadDir(dir)
		if err != nil || len(names) != 1 || names[0].Name() != "results.json" {
			t.Fatal("unexpected output files")
		}
		data, err := os.ReadFile(filepath.Join(dir, "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	a, b := read(left), read(right)
	var out, errout bytes.Buffer
	if err := run(t.Context(), []string{left, right}, &out, &errout); err != nil || errout.Len() != 0 ||
		!strings.Contains(out.String(), "|Pooled|B − D|0|1|5|0|0|-16.67 pp|1|1|") {
		t.Fatal("unexpected Markdown", err)
	}
	out.Reset()
	if err := run(t.Context(), []string{"-json", left, right}, &out, &errout); err != nil {
		t.Fatal(err)
	}
	var got benchmeta.Report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || !got.Eligible || got.Pooled.Families != 6 ||
		got.Pooled.Pairs[0].RightOnly != 1 || errout.Len() != 0 || strings.Contains(out.String(), "private-") {
		t.Fatal("unexpected JSON", err)
	}
	if !bytes.Equal(a, read(left)) || !bytes.Equal(b, read(right)) {
		t.Fatal("modified counters")
	}
	if err := run(t.Context(), []string{left, right}, brokenOutput{}, io.Discard); err == nil || strings.Contains(err.Error(), "private-") {
		t.Fatal("ignored or leaked a write error")
	}
	delete(second.Trials, second.Key("D", 1, 1))
	out.Reset()
	if err := run(t.Context(), []string{left, second.Write(t)}, &out, &errout); !errors.Is(err, benchmeta.ErrIncomplete) ||
		!strings.Contains(out.String(), "Descriptive counts only") {
		t.Fatal("expected incomplete report and nonzero status", err)
	}
}

type brokenOutput struct{}

func (brokenOutput) Write([]byte) (int, error) { return 0, errors.New("private-failure") }

func TestCLIRejectsInvalidInputWithoutEcho(t *testing.T) {
	var out, errout bytes.Buffer
	if err := run(t.Context(), []string{"-help"}, &out, &errout); err != nil || out.String() != usage || errout.Len() != 0 {
		t.Fatal(err)
	}
	empty := t.TempDir()
	for _, args := range [][]string{{}, {"one"}, {"-private-flag"}, {"-json=private-value"}, {filepath.Join(empty, "private-input"), empty}, {empty, empty}} {
		out.Reset()
		errout.Reset()
		err := run(t.Context(), args, &out, &errout)
		if err == nil || out.Len() != 0 || strings.Contains(errout.String()+err.Error(), "private-") || strings.Contains(err.Error(), empty) {
			t.Fatal("invalid input leaked or yielded a report")
		}
	}
}
