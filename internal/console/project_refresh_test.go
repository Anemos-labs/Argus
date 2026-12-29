package console

import (
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/review"
)

func TestMetadataRefreshChecksConsentAndPreservesHistory(t *testing.T) {
	f := trustConsole(t, true, true)
	original := f.state().project(t, "71-701")
	original.GitHubReports = true
	original.Gate = "high"
	f.call(atlasSettings, original.Policy, 200)
	old := f.state().project(t, "71-701")
	const route = atlasAPI + "refresh"
	req := map[string]any{"policyRevision": old.PolicyRevision, "branch": "stable"}
	f.call(route, req, 400)
	req["private"] = false
	f.call(route, req, 409)
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	job := f.next()
	f.remote.mu.Lock()
	f.remote.repos[0].DefaultBranch, f.remote.repos[0].Private = "stable", false
	f.remote.mu.Unlock()
	f.call(route, req, 409)
	job.result <- review.Outcome{Status: "completed"}
	f.idle()
	req["private"] = true
	f.call(route, req, 409)
	req["private"] = false
	f.call(route, req, 200)
	f.call(route, req, 409)
	state := f.state()
	p := state.project(t, "71-701")
	if p.Branch != "stable" || p.Private || p.Gate != "high" || p.Automatic || p.AllowCommands || p.MapRefresh || p.GitHubReports || p.PolicyRevision == old.PolicyRevision || len(state.Runs) != 1 {
		t.Fatal("refresh did not preserve history, retire obsolete permissions and keep the review policy")
	}
}

func TestFixturePathsAreProjectOwnedAndPreviewed(t *testing.T) {
	f := trustConsole(t, true, false)
	f.register(71, "Atlas/Library", 200)
	p := f.state().project(t, "71-702")
	settings := libraryAPI + "settings"
	p.FixturePaths = []string{"*/**"}
	f.call(settings, p.Policy, 400)
	patterns := []string{"benchmarks/*/*/head/**", "benchmarks/*/*/base/**"}
	p.FixturePaths = patterns
	f.call(settings, p.Policy, 200)
	v := f.preview(libraryAPI, 4)
	if !v.Restricted || !slices.Equal(v.FixturePaths, patterns) {
		t.Fatal("wrong approved scope")
	}
	p.FixturePaths = nil
	p.Gate = "high"
	f.call(settings, p.Policy, 200)
	f.call(libraryAPI+"run", approvedRun(v), 409)
	v = f.preview(libraryAPI, 4)
	if !slices.Equal(v.FixturePaths, patterns) {
		t.Fatal("omission cleared the stored setting")
	}
	f.call(libraryAPI+"run", approvedRun(v), 200)
	job := f.next()
	if !slices.Equal(job.cfg.FixturePaths, patterns) {
		t.Fatal("dispatch lost previewed project scope")
	}
	job.result <- review.Outcome{Status: "completed"}
	f.idle()
	current := f.state().project(t, "71-702")
	edit := struct {
		settingsRequest
		FixturePaths []string `json:"fixturePaths"`
	}{settingsEdit(current), []string{}}
	f.call(settings, edit, 200)
	if len(f.preview(libraryAPI, 4).FixturePaths) > 0 {
		t.Fatal("explicit clear was ignored")
	}
}
