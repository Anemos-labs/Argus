package constraints

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/codemap"
)

// Exercise the same isolated histories as a dry benchmark, including the
// caller a reviewer can find from the changed implementation. The separate
// verify.py command checks behaviour by executing these trusted fixtures.
func TestContractHistories(t *testing.T) {
	families := map[string]struct{ language, helper, caller string }{
		"booth-order":  {"python", "ballot.py", "board.py"},
		"booking-fee":  {"javascript", "deposit.js", "invoice.js"},
		"tag-sequence": {"javascript", "grouping.js", "labels.js"},
		"trim-range":   {"python", "fader.py", "meter.py"},
	}
	cache := t.TempDir()
	seen := map[string]int{}
	err := bench.VisitSnapshots(t.Context(), ".", func(id, pair, checkout, base, head string) error {
		want, ok := families[pair]
		if !ok {
			t.Fatalf("unexpected pair %q", pair)
		}
		data, err := os.ReadFile(filepath.Join(id, "case.json"))
		if err != nil {
			return err
		}
		var manifest struct {
			Split, Suite, Language string
			Expected               []struct {
				Path, Description, Pattern string
				Start, End                 int
			}
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			return err
		}
		if manifest.Split != "holdout" || manifest.Suite != "correctness" ||
			manifest.Language != want.language || len(manifest.Expected) > 1 {
			t.Errorf("%s: unexpected split, suite, language or label count", id)
		}
		for _, label := range manifest.Expected {
			if label.Path != want.helper || label.Start != label.End ||
				!regexp.MustCompile(label.Pattern).MatchString(label.Description) {
				t.Errorf("%s: expected one helper line and a matching explanation", id)
			}
		}
		files, err := os.ReadDir(checkout)
		if err != nil {
			return err
		}
		var names []string
		for _, file := range files {
			if file.Name() != ".git" {
				names = append(names, file.Name())
			}
		}
		allowed := []string{"CONTRACT.md", want.caller, want.helper}
		slices.Sort(allowed)
		if !slices.Equal(names, allowed) {
			t.Errorf("%s: unexpected snapshot files %v", id, names)
		}
		report, err := codemap.Analyze(t.Context(), codemap.Request{
			Dir: checkout, CacheDir: cache, Installation: 1, Repo: "synthetic/" + id, Base: base, Head: head,
		})
		if err != nil {
			return err
		}
		if !slices.Equal(report.ChangedPaths, []string{want.helper}) ||
			!slices.Equal(report.ImpactedPaths, []string{want.caller}) {
			t.Errorf("%s: changed %v, impacted %v", id, report.ChangedPaths, report.ImpactedPaths)
		}
		seen[pair]++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for pair := range families {
		if seen[pair] != 2 {
			t.Errorf("%s: expected both halves of the pair", pair)
		}
	}
}
