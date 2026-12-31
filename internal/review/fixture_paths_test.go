package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestFixtureScopeIsAnExplicitDirectoryBoundary(t *testing.T) {
	for _, pat := range []string{"", "/**", "**", "*/head/**", "x/**/head/**", "x/../**", "x/./**", "x//**", "x/*y/**", "foo", "foo/bar/*", "x\\foo/**", "x/abc /**", strings.Repeat("a", 254) + "/**"} {
		if ValidFixturePaths([]string{pat}) {
			t.Errorf("accepted %q", pat)
		}
	}
	pat := "benchmarks/*/*/head/**"
	if !ValidFixturePaths([]string{pat, "test-data/v1.1/__mock__/**"}) || ValidFixturePaths(strings.Fields(strings.Repeat("test/** ", 17))) {
		t.Fatal("directory limits")
	}
	for path, want := range map[string]bool{
		"benchmarks/test/name/head/foo/bar.go": true, "benchmarks/test/name/head/a": true,
		"benchmarks/test/name/head": false, "benchmarks/test/name/heading/x": false, "benchmarks/test/name/head.go": false,
		"benchmarks/test/name/base/x": false, "benchmarks/test/name/case.json": false, "benchmarks/test/head/x": false,
		"src/benchmarks/x/y/head/a": false, "benchmarks//x/head/a": false, "Benchmarks/x/y/head/a": false,
	} {
		if matchesFixture(pat, path) != want {
			t.Errorf("scope mismatch for %q", path)
		}
	}
}

func TestModelScopeKeepsInventoryAndOmissions(t *testing.T) {
	d := passFixture(4, 8)
	for i, path := range []string{"cases/one/head/main.go", "cases/one/case.json", "src/main.go", "cases/one/head/icon.png"} {
		d.Files[i].Path = path
		d.Pieces[i].Files[0].Path = path
	}
	d.BinaryFiles = 1
	d.Pieces = d.Pieces[:3]
	d.Partial = true
	d.Pieces[2].Context = "token = example"
	job := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Restricted: true}}
	cfg := Config{FileOnly: true, Restricted: true, FixturePaths: []string{"cases/*/head/**"}}
	scoped, n := modelScope(cfg, job, d)
	passes, c := planPasses(scoped, 0)
	if len(d.Pieces) != 3 || len(scoped.Files) != 4 || len(scoped.Pieces) != 2 || n != 1 || c.Excluded != 1 || c.Binary != 1 || !scoped.Partial || len(passes) != 1 || passes[0].Files[0].Path != "cases/one/case.json" {
		t.Fatal("incorrect scope or omission accounting")
	}
	for _, change := range []func(*Config, *webhook.Job){
		func(c *Config, j *webhook.Job) { c.FileOnly = false },
		func(c *Config, j *webhook.Job) { c.Restricted = false },
		func(c *Config, j *webhook.Job) { c.FixturePaths = nil },
		func(c *Config, j *webhook.Job) { c.FixturePaths = []string{"cases/**", "*/**"} },
		func(c *Config, j *webhook.Job) { j.Approval = nil },
		func(c *Config, j *webhook.Job) { j.Approval = &webhook.Approval{} },
		func(c *Config, j *webhook.Job) { j.Reason = "webhook" },
	} {
		cf, j := cfg, job
		change(&cf, &j)
		if scope, count := modelScope(cf, j, d); count != 0 || len(scope.Pieces) != 3 {
			t.Fatal("scope applied outside approved review")
		}
	}
	// With no in-scope task a review must never claim verification.
	runner := Runner{Cfg: cfg}
	result := Outcome{Restricted: true}
	fixture := changes.Diff{Files: d.Files[:1], Pieces: d.Pieces[:1], InventoryComplete: true}
	report, err := runner.reviewPasses(t.Context(), "", "", "base", job, fixture, &result, func(string) {}, nil)
	if err != nil || report != nil || result.Coverage.Paths != 0 || result.Coverage.Fixtures != 1 || result.Coverage.Verified != 0 {
		t.Fatal("all-fixture review promoted to successful")
	}
}

func TestFixtureReportSeparatesCoverage(t *testing.T) {
	out := savedReportExample()
	out.Coverage.Fixtures = 22
	body, _, _, err := GitHubReportBody("o/r", 3, out, "findings")
	if err != nil || !strings.Contains(body, "13 of 16 in-scope paths") || !strings.Contains(body, "38 total changed paths") || !strings.Contains(body, "**22** fixture paths outside model scope") || !strings.Contains(out.Coverage.description(), "22 fixture paths outside model scope") {
		t.Fatal("coverage conflated fixtures and unverified files")
	}
}

func TestSavedScanFilter(t *testing.T) {
	patterns := []string{"fixtures/**"}
	f := SavedScanFilter("main", true, patterns)
	patterns[0] = "source/**"
	if !f.Exclude("fixtures/in.js") || f.Exclude("source/in.js") || f.Key == "" ||
		f.Key != SavedScanFilter("main", true, []string{"fixtures/**"}).Key {
		t.Fatal("scan configuration changed after creation")
	}
	for _, changed := range []*codemap.ScanFilter{
		SavedScanFilter("other", true, []string{"fixtures/**"}),
		SavedScanFilter("main", false, []string{"fixtures/**"}),
		SavedScanFilter("main", true, patterns),
		SavedScanFilter("main", true, nil),
	} {
		if f.Key == changed.Key {
			t.Fatal("comparison shared across settings")
		}
	}
	if g := SavedScanFilter("", true, patterns); g.Key != "" || !g.Exclude("source/in.js") {
		t.Fatal("missing branch changed exclusions")
	}
	if g := SavedScanFilter("main", true, []string{"?"}); g.Key != "" || !g.Exclude("app.ts") {
		t.Fatal("invalid policy")
	}
}
