package selfreview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/codemap"
)

const sourceRevision = "0b66e01f0d2daf1f9cef0d4a1870813ead131f0a"

func snapshotDigest(t *testing.T, id string) string {
	t.Helper()
	var paths []string
	err := fs.WalkDir(os.DirFS(id), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file in %s", id)
		}
		if p != "case.json" {
			side, relative, ok := strings.Cut(p, "/")
			code := strings.HasPrefix(relative, "internal/") && strings.HasSuffix(relative, ".go") && !strings.HasSuffix(relative, "_test.go")
			if !ok || (side != "base" && side != "head") || (relative != "CONTRACT.md" && relative != "go.mod" && !code) {
				return fmt.Errorf("unexpected review material in %s", id)
			}
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(paths)
	digest := sha256.New()
	for _, path := range paths {
		b, err := os.ReadFile(filepath.Join(id, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(digest, "%s\x00%s\x00", path, b)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// This check works with shallow Git checkouts. It reads the saved inputs and
// maps fresh synthetic histories without invoking any of the fixture code.
func TestPinnedCases(t *testing.T) {
	var provenance struct {
		Commit  string
		Cases   map[string]string
		Sources map[string]string
	}
	readJSON(t, "provenance.json", &provenance)
	if provenance.Commit != sourceRevision || len(provenance.Cases) != 12 || len(provenance.Sources) == 0 {
		t.Fatal("unexpected self-review provenance")
	}
	cache := t.TempDir()
	groups := map[string]int{}
	err := bench.VisitSnapshots(t.Context(), ".", func(id, pair, checkout, base, head string) error {
		if got := snapshotDigest(t, id); got != provenance.Cases[id] {
			return fmt.Errorf("snapshot or label drift for %s", id)
		}
		delete(provenance.Cases, id)
		groups[pair]++
		var c struct {
			Language, Split string
			Expected        []struct{ Pattern, Description, Path string }
		}
		readJSON(t, filepath.Join(id, "case.json"), &c)
		if c.Language != "go" || c.Split != "holdout" || len(c.Expected) > 1 {
			return fmt.Errorf("invalid case %s", id)
		}
		for _, e := range c.Expected {
			if !regexp.MustCompile(e.Pattern).MatchString(e.Description) {
				return fmt.Errorf("reference text for %s does not match its scorer", id)
			}
		}
		report, err := codemap.Analyze(t.Context(), codemap.Request{
			Dir: checkout, CacheDir: cache, Installation: 1, Repo: "synthetic/" + id, Base: base, Head: head,
		})
		if err != nil {
			return err
		}
		if report.Changed != 2 || report.HeadParsed != 2 {
			return fmt.Errorf("expected a two-file refactor for %s", id)
		}
		for _, l := range report.Links {
			if l.From != l.To && slices.Contains(report.ChangedPaths, l.From) && slices.Contains(report.ChangedPaths, l.To) {
				return nil
			}
		}
		return fmt.Errorf("no mapped edge between the changed files for %s", id)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 6 || len(provenance.Cases) != 0 {
		t.Fatal("missing self-review cases")
	}
	for pair, count := range groups {
		if count != 2 {
			t.Errorf("unpaired family %s", pair)
		}
		if _, err := os.Stat(filepath.Join(".checks", pair+"_test.go")); err != nil {
			t.Error(err)
		}
	}
}
