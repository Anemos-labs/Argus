package console

import (
	"os"
	"testing"

	"github.com/anemos-labs/argus/internal/review"
)

func TestCatalogKeepsDistinctContextCountsWithoutBackfillingOlderReports(t *testing.T) {
	t.Parallel()
	p := feedbackProject(11, 12, "org/project")
	old := feedbackReview(p, "excerpts")
	old.Sources = &review.ReviewSources{Searchable: 20, Tests: 3}
	current := feedbackReview(p, "files")
	want := review.ContextFiles{Edited: 1, Source: 2, Tests: 1, Docs: 1, LookupOnly: 1}
	current.Sources = &review.ReviewSources{Files: &want, Searchable: 20, Changed: 1, Source: 4, Tests: 3, Guidance: 1,
		SearchPlans: 2, Lookups: 1, Matched: 1, SuggestedLocations: 8, ChosenLocations: 1, IncludedLocations: 1}
	db := catalog{Version: 1, Projects: []Project{p}, Runs: []Run{old, current}}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := db.save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := load(dir)
	if err != nil || len(got.Runs) != 2 {
		t.Fatal("could not read mixed reports", err)
	}
	if r := got.run(old.ID); r == nil || r.Sources == nil || r.Sources.Tests != 3 || r.Sources.Files != nil || r.Sources.SuggestedLocations != 0 {
		t.Fatal("older report changed")
	}
	if r := got.run(current.ID); r == nil || r.Sources == nil || r.Sources.Files == nil ||
		*r.Sources.Files != want || r.Sources.Tests != 3 || r.GateConclusion != current.GateConclusion ||
		r.Sources.SuggestedLocations != 8 || r.Sources.ChosenLocations != 1 || r.Sources.IncludedLocations != 1 {
		t.Fatal("lost file counts or review result")
	}
}
