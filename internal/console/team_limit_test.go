package console

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/review"
)

func TestConsoleReviewTeamBounds(t *testing.T) {
	f, p := panelConsole(t)
	f.s.heimdallm = true
	roster := []string{"heimdallm/example/one", "heimdallm/example/two"}
	for _, tc := range []struct {
		name         string
		team         int
		models       []string
		panel, valid bool
	}{
		{"astra minimum", 8, nil, false, true},
		{"astra maximum", 32, []string{}, false, true},
		{"astra overflow", 33, nil, false, false},
		{"panel maximum", 32, nil, true, true},
		{"panel overflow", 33, nil, true, false},
		{"panel with roster", 256, roster, true, false},
		{"mixed too small", 7, roster, false, false},
		{"mixed minimum", 8, roster, false, true},
		{"mixed expanded", 33, roster[:1], false, true},
		{"mixed uneven", 255, roster, false, true},
		{"mixed maximum", 256, roster, false, true},
		{"mixed overflow", 257, roster, false, false},
		{"invalid roster", 256, []string{""}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := p
			project.Team, project.Models, project.Panel = tc.team, tc.models, tc.panel
			if project.valid() != tc.valid || f.s.canStart(project, 1) != tc.valid {
				t.Fatalf("settings or dispatch disagreed with expected validity %t", tc.valid)
			}
			newer, older := deltaRun(2), deltaRun(1)
			for _, r := range []*Run{&newer, &older} {
				r.Team, r.Models, r.Panel = tc.team, tc.models, tc.panel
			}
			want := "unavailable"
			if tc.valid {
				want = "available"
			}
			if got := CompareFindings([]Run{newer, older}, newer.ID).State; got != want {
				t.Fatalf("comparison = %q, want %q", got, want)
			}
		})
	}
}

func TestConsoleLargeTeamSettingsAndHistory(t *testing.T) {
	f, p := panelConsole(t)
	p.Team = 256
	p.Models = []string{"heimdallm/example/one", "heimdallm/example/two", "heimdallm/example/three"}
	f.call(atlasSettings, p.Policy, 409) // Valid roster, provider disconnected.
	f.s.heimdallm = true
	f.call(atlasSettings, p.Policy, 200)
	bad := p.Policy
	bad.Team++
	f.call(atlasSettings, bad, 400)
	bad.Team, bad.Models = 256, nil
	f.call(atlasSettings, bad, 400)
	bad.Panel = true
	f.call(atlasSettings, bad, 400)
	if !f.s.admit(panelJob(p, 1)) {
		t.Fatal("valid roster was refused after rejected edits")
	}
	job := f.next()
	if job.cfg.Team != 256 || job.cfg.Panel || !slices.Equal(job.cfg.Models, p.Models) {
		t.Fatal("dispatch lost the original review profile")
	}
	var feed struct {
		Runs map[string]liveActivity `json:"runs"`
	}
	if err := json.Unmarshal(f.call("/api/activity", nil, 200), &feed); err != nil {
		t.Fatal(err)
	}
	activity := feed.Runs[job.job.ID]
	if len(activity.Groups) != len(p.Models) {
		t.Fatal("unexpected number of model groups")
	}
	// The sandbox gateway uses a single shared assignment. Keep the
	// saved 256 limit but divide only eight reader slots across models.
	for i, expected := range []int{3, 3, 2} {
		if activity.Groups[i].Expected != expected {
			t.Fatal("worker allocation exceeded the per-file limit")
		}
	}
	job.result <- review.Outcome{Status: "completed"}
	f.idle()
	db, err := load(f.cfg.State)
	if err != nil || len(db.Projects) != 1 || len(db.Runs) != 1 ||
		db.Projects[0].Team != 256 || db.Runs[0].Team != 256 ||
		!slices.Equal(db.Projects[0].Models, p.Models) || !slices.Equal(db.Runs[0].Models, p.Models) {
		t.Fatalf("catalog did not preserve the project and dispatched roster: %v", err)
	}
}

func TestConsoleLargeTeamComparisonChanges(t *testing.T) {
	newer, older := deltaRun(2), deltaRun(1)
	newer.Models = []string{"heimdallm/example/one", "heimdallm/example/two"}
	older.Models = slices.Clone(newer.Models)
	newer.Team, older.Team = 256, 255
	if got := CompareFindings([]Run{newer, older}, newer.ID).State; got != "profile_changed" {
		t.Fatalf("team change = %q", got)
	}
	older.Team = 256
	slices.Reverse(older.Models)
	if got := CompareFindings([]Run{newer, older}, newer.ID).State; got != "profile_changed" {
		t.Fatalf("roster change = %q", got)
	}
	older.Team = 257
	if got := CompareFindings([]Run{newer, older}, newer.ID).State; got != "unavailable" {
		t.Fatalf("out-of-range prior team = %q", got)
	}
}
