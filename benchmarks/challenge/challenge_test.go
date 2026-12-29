package challenge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/reviewer/internal/bench"
	"github.com/anemos-labs/reviewer/internal/codemap"
)

// Exercise the same manifest checks, synthetic commits and map as a trial.
// No fixture code, policy runner or model executes in this test.
func TestChallengeHistories(t *testing.T) {
	cache := t.TempDir()
	seen := map[string]int{}
	suites := map[string]int{}
	languages := map[string]int{}
	err := bench.VisitSnapshots(t.Context(), ".", func(id, pair, checkout, base, head string) error {
		var c struct {
			Language, Suite, Split string
			Expected               []struct{ Path, Description, Pattern string }
		}
		readJSON(t, filepath.Join(id, "case.json"), &c)
		if c.Split != "holdout" || len(c.Expected) > 1 {
			t.Errorf("%s: unexpected split or labels", id)
		}
		for _, name := range []string{"case.json", ".truth", "verify.py", "challenge_test.go"} {
			if _, err := os.Lstat(filepath.Join(checkout, name)); !os.IsNotExist(err) {
				t.Errorf("%s: benchmark material in the review", id)
			}
		}
		if _, err := os.Stat(filepath.Join(checkout, "POLICY.md")); err != nil {
			return err
		}
		report, err := codemap.Analyze(t.Context(), codemap.Request{
			Dir: checkout, CacheDir: cache, Installation: 1, Repo: "synthetic/" + id, Base: base, Head: head,
		})
		if err != nil {
			return err
		}
		caller := map[string]string{"go": "app.go", "javascript": "app.js", "python": "app.py"}[c.Language]
		if report.Changed < 3 || !slices.Contains(report.ChangedPaths, caller) || len(report.Links) == 0 {
			t.Errorf("%s: missing a changed caller or cross-module links", id)
		}
		for _, e := range c.Expected {
			if !regexp.MustCompile(e.Pattern).MatchString(strings.Join(strings.Fields(e.Description), " ")) {
				t.Errorf("%s: pattern misses the reference explanation", id)
			}
			if !slices.Contains(report.ChangedPaths, e.Path) {
				t.Errorf("%s: labeled path missing from changed files", id)
			}
		}
		seen[pair]++
		suites[c.Suite]++
		languages[c.Language]++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) < 6 {
		t.Fatal("missing policy families")
	}
	for pair, count := range seen {
		if count != 2 {
			t.Errorf("%s has %d snapshots", pair, count)
		}
		checkScenarios(t, pair)
	}
	for _, suite := range []string{"access", "consent", "retention"} {
		if suites[suite] < 4 {
			t.Errorf("missing %s controls", suite)
		}
	}
	for _, language := range []string{"go", "javascript", "python"} {
		if languages[language] < 4 {
			t.Errorf("missing %s coverage", language)
		}
	}
}

func checkScenarios(t *testing.T, pair string) {
	t.Helper()
	var table struct {
		Batch string
		Cases []struct {
			Name           string
			Request        map[string]json.RawMessage
			Expect, Seeded []string
		}
	}
	readJSON(t, filepath.Join(".truth", pair+".json"), &table)
	affected := 0
	names := map[string]bool{}
	for _, row := range table.Cases {
		if row.Name == "" || names[row.Name] || row.Request[table.Batch] == nil || row.Expect == nil {
			t.Errorf("%s: invalid or duplicate scenario %q", pair, row.Name)
		}
		names[row.Name] = true
		if row.Seeded != nil {
			if slices.Equal(row.Expect, row.Seeded) {
				t.Errorf("%s: empty witness %q", pair, row.Name)
			}
			affected++
		}
	}
	if affected < 2 || len(table.Cases)-affected < 2 {
		t.Errorf("%s: need both affected and unaffected inputs", pair)
	}
}

func readJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, value); err != nil {
		t.Fatal(err)
	}
}
