package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/benchmeta/testdata/synthetic"
)

func TestStabilityCommandFormats(t *testing.T) {
	input := func(seed int) synthetic.Matrix {
		m := synthetic.New("sample", 1, 1, "E")
		for i := range m.Samples {
			m.Samples[i].Split = "dev"
			m.Samples[i].Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d-%d", seed, i))))
		}
		return m
	}
	a, b, c := input(0), input(1), input(2)
	b.Miss("E", 0, 1)
	dirs := []string{a.Write(t), b.Write(t), c.Write(t)}
	var out, errout bytes.Buffer
	if err := run(t.Context(), dirs, &out, &errout); err != nil || errout.Len() != 0 ||
		!strings.Contains(out.String(), "|All|E|1|0|0|0|0|1|0|") || strings.Contains(out.String(), "private-") {
		t.Fatal("unexpected Markdown", err)
	}
	out.Reset()
	if err := run(t.Context(), append([]string{"-json"}, dirs...), &out, &errout); err != nil {
		t.Fatal(err)
	}
	var report bench.StabilityReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || !report.ObservationsComplete || !report.ResourcesComplete ||
		len(report.Rows) != 3 || report.Rows[1].Families.Lost != 1 || report.Rows[2].Families.StablePerfect != 1 || strings.Contains(out.String(), "private-") {
		t.Fatal("unexpected JSON", err)
	}
	for _, dir := range dirs {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 1 || files[0].Name() != "results.json" {
			t.Fatal("mutated output directory")
		}
	}
	delete(c.Trials, c.Key("E", 0, 1))
	out.Reset()
	if err := run(t.Context(), []string{"-json", dirs[0], c.Write(t)}, &out, &errout); !errors.Is(err, bench.ErrStabilityIncomplete) ||
		!strings.Contains(out.String(), `"observations_complete": false`) || !strings.Contains(out.String(), `"difference": null`) {
		t.Fatal("missing measurements yielded a successful result", err)
	}
	if err := run(t.Context(), dirs, refuseWrites{}, io.Discard); err == nil || strings.Contains(err.Error(), "private-") {
		t.Fatal("ignored or exposed write error")
	}
}

type refuseWrites struct{}

func (refuseWrites) Write([]byte) (int, error) { return 0, errors.New("private-failure") }

func TestStabilityHelpAndInvalidArguments(t *testing.T) {
	var out, errout bytes.Buffer
	if err := run(t.Context(), []string{"-h"}, &out, &errout); err != nil || out.String() != usage || errout.Len() != 0 {
		t.Fatal(err)
	}
	empty := t.TempDir()
	for _, args := range [][]string{{}, {empty}, {empty, empty}, {"-private-flag"}, {"-json=private-argument"}, {empty + "/private-name", empty}} {
		out.Reset()
		errout.Reset()
		err := run(t.Context(), args, &out, &errout)
		if err == nil || out.Len() != 0 || strings.Contains(errout.String()+err.Error(), "private-") || strings.Contains(errout.String()+err.Error(), empty) {
			t.Fatal("invalid invocation accepted or echoed")
		}
	}
}
