package console

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/review"
)

const atlasSettings = atlasAPI + "settings"

func settingsEdit(p ghProjectView) settingsRequest {
	return settingsRequest{Policy: p.Policy, PolicyRevision: p.PolicyRevision}
}

func TestStrictGateSelection(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	edit := settingsEdit(f.state().project(t, "71-701"))
	for _, gate := range []string{"high", "high-strict", "all-strict", "all", "off"} {
		before := edit
		edit.Gate = gate
		f.call(atlasSettings, edit, http.StatusOK)
		edit = settingsEdit(f.state().project(t, "71-701"))
		if edit.Gate != gate || edit.PolicyRevision == before.PolicyRevision {
			t.Fatalf("gate %s did not persist as a new policy", gate)
		}
		checkSettingsConflict(t, f, before)
	}
	for _, gate := range []string{"strict", "off-strict", "all-strict-strict", "high-other"} {
		invalid := edit
		invalid.Gate = gate
		f.call(atlasSettings, invalid, http.StatusBadRequest)
	}
}

func checkSettingsConflict(t *testing.T, f *githubConsole, edit settingsRequest) {
	t.Helper()
	before := settingsEdit(f.state().project(t, "71-701"))
	response := f.call(atlasSettings, edit, http.StatusConflict)
	if before.PolicyRevision == "" || !bytes.Contains(response, []byte("settings changed")) ||
		bytes.Contains(response, []byte(before.PolicyRevision)) {
		t.Fatal("missing settings conflict or response disclosed a replacement revision")
	}
	if after := settingsEdit(f.state().project(t, "71-701")); !reflect.DeepEqual(after, before) {
		t.Fatal("a rejected form changed the active policy or its revision")
	}
}

func TestSettingsRevisionRequiredAndProjectScoped(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	state := f.state()
	atlas := settingsEdit(state.project(t, "71-701"))
	hera := settingsEdit(state.project(t, "72-801"))
	if atlas.PolicyRevision == "" || hera.PolicyRevision == "" || atlas.PolicyRevision == hera.PolicyRevision {
		t.Fatal("projects with the same repository basename need distinct initial revisions")
	}
	edit := atlas
	edit.Team, edit.Gate, edit.Budget, edit.MemoryDays = 12, "high", 8.25, 19
	checkSettingsConflict(t, f, settingsRequest{Policy: edit.Policy})
	// Exercise an omitted field too. Passing Policy itself to f.call would
	// automatically attach the latest revision.
	f.call(atlasSettings, struct{ Policy }{edit.Policy}, http.StatusConflict)
	checkSettingsConflict(t, f, settingsRequest{Policy: edit.Policy, PolicyRevision: hera.PolicyRevision})
	invalid := edit
	invalid.Team = 0
	f.call(atlasSettings, invalid, http.StatusBadRequest)
	f.call(atlasSettings, edit, http.StatusOK)
	state = f.state()
	saved := settingsEdit(state.project(t, "71-701"))
	if saved.PolicyRevision == "" || saved.PolicyRevision == atlas.PolicyRevision || !reflect.DeepEqual(saved.Policy, edit.Policy) {
		t.Fatal("valid form did not persist with a fresh revision")
	}
	if !reflect.DeepEqual(settingsEdit(state.project(t, "72-801")), hera) {
		t.Fatal("updating a project changed another installation's revision")
	}
	checkSettingsConflict(t, f, atlas)
	// A separate editor on the untouched project can still save its form.
	hera.Team = 16
	f.call("/api/projects/72-801/settings", hera, http.StatusOK)
	if !reflect.DeepEqual(settingsEdit(f.state().project(t, "71-701")), saved) {
		t.Fatal("an unrelated save invalidated the first project")
	}
}

func TestSettingsRevisionRetiresBothFormsAfterDisableAndEnable(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	start := settingsEdit(f.state().project(t, "71-701"))
	disable := start
	disable.Enabled = false
	f.call(atlasSettings, disable, http.StatusOK)
	paused := settingsEdit(f.state().project(t, "71-701"))
	if paused.Enabled || paused.PolicyRevision == "" || paused.PolicyRevision == start.PolicyRevision {
		t.Fatal("disabling a project failed to retire its previous revision")
	}
	enable := paused
	enable.Enabled = true
	f.call(atlasSettings, enable, http.StatusOK)
	restored := settingsEdit(f.state().project(t, "71-701"))
	if !reflect.DeepEqual(start.Policy, restored.Policy) || restored.PolicyRevision == "" ||
		restored.PolicyRevision == start.PolicyRevision || restored.PolicyRevision == paused.PolicyRevision {
		t.Fatal("restoring identical settings must still distinguish both older editors")
	}
	start.Team = 14
	checkSettingsConflict(t, f, start)
	checkSettingsConflict(t, f, paused)
}

func TestSettingsRevisionMigrationAndReRegistration(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	before := f.state()
	hera := settingsEdit(before.project(t, "72-801"))

	// Simulate an upgrade in the fixture's isolated catalog. Only one
	// project predates settings revisions.
	f.s.Close()
	legacy, err := load(f.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	legacy.project("71-701").PolicyRevision = ""
	if err := legacy.save(f.cfg.State); err != nil {
		t.Fatal(err)
	}
	f.open()
	loaded := f.state()
	migrated := settingsEdit(loaded.project(t, "71-701"))
	if migrated.PolicyRevision == "" || migrated.PolicyRevision == hera.PolicyRevision ||
		!reflect.DeepEqual(migrated.Policy, before.project(t, "71-701").Policy) ||
		!reflect.DeepEqual(settingsEdit(loaded.project(t, "72-801")), hera) {
		t.Fatal("missing revision was not assigned independently of the existing project")
	}
	f.s.Close()
	f.open()
	if !reflect.DeepEqual(settingsEdit(f.state().project(t, "71-701")), migrated) {
		t.Fatal("migration did not persist its first revision")
	}

	// Re-registering the exact same repository after removal reuses the
	// project ID. Its old settings editor must no longer be authoritative.
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 200)
	f.register(71, "Atlas/Beacon", 200)
	migrated.Team = 21
	checkSettingsConflict(t, f, migrated)
}

func TestSettingsRevisionSimultaneousEditsHaveOneWinner(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	ctx := t.Context()
	for range 3 {
		current := settingsEdit(f.state().project(t, "71-701"))
		edits := [2]settingsRequest{current, current}
		edits[0].Team, edits[0].Gate, edits[0].Depth = current.Team+1, "high", "deep"
		edits[1].Team, edits[1].Gate, edits[1].Depth = current.Team+2, "all", "survey"
		var forms [2]string
		for i, edit := range edits {
			raw, err := json.Marshal(edit)
			if err != nil {
				t.Fatal(err)
			}
			forms[i] = string(raw)
		}
		// Prepare both requests from the same snapshot. Neither goroutine
		// refreshes the form or invokes a testing.T failure method.
		var ready, done sync.WaitGroup
		ready.Add(len(forms))
		start := make(chan struct{})
		var status [2]int
		for i, form := range forms {
			done.Go(func() {
				ready.Done()
				<-start
				status[i] = archivePost(ctx, f, atlasSettings, form)
			})
		}
		ready.Wait()
		close(start)
		done.Wait()
		winner := 0
		if status[1] == http.StatusOK {
			winner = 1
		}
		if status[winner] != http.StatusOK || status[1-winner] != http.StatusConflict {
			t.Fatalf("expected one commit and one stale form, got %v", status)
		}
		saved := settingsEdit(f.state().project(t, "71-701"))
		if saved.PolicyRevision == "" || saved.PolicyRevision == current.PolicyRevision ||
			!reflect.DeepEqual(saved.Policy, edits[winner].Policy) {
			t.Fatal("saved policy did not exactly match the successful editor")
		}
		checkSettingsConflict(t, f, edits[1-winner])
	}
}

func TestSettingsRevisionRemainsUsableAcrossMapAndRestart(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	edit := settingsEdit(f.state().project(t, "71-701"))
	edit.MemoryDays = 27
	edit.Team = 15
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	job := f.next()
	if job.job.Number != 0 || f.state().project(t, "71-701").PolicyRevision != edit.PolicyRevision {
		t.Fatal("starting a map build invalidated the open settings editor")
	}
	head := strings.Repeat("a", 40)
	job.result <- review.Outcome{Status: "completed", Map: &codemap.Report{Base: head, Files: 9}}
	mapped := f.idle().project(t, "71-701")
	if mapped.Map == nil || mapped.Map.Base != head || mapped.MapAt == nil || mapped.PolicyRevision != edit.PolicyRevision {
		t.Fatal("completed map was lost or invalidated the settings revision")
	}
	f.s.Close()
	f.open()
	f.register(71, "Atlas/Beacon", 200)
	reloaded := f.state().project(t, "71-701")
	if reloaded.PolicyRevision != edit.PolicyRevision || reloaded.Map == nil || reloaded.Map.Base != head {
		t.Fatal("restart or unchanged project refresh retired a current form")
	}
	f.call(atlasSettings, edit, http.StatusOK)
	saved := f.state().project(t, "71-701")
	if !reflect.DeepEqual(saved.Policy, edit.Policy) || saved.PolicyRevision == edit.PolicyRevision ||
		saved.Map == nil || saved.Map.Base != head || saved.MapAt == nil || !saved.MapAt.Equal(*mapped.MapAt) {
		t.Fatal("saving the pre-build form overwrote the newer code map")
	}
}

func TestSettingsRevisionChangesWithVisibilityAndDefaultBranch(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	before := f.state().project(t, "71-701")
	for _, change := range []string{"visibility", "branch"} {
		edit := settingsEdit(before)
		edit.Team++ // valid on both public and private repositories
		f.remote.mu.Lock()
		if change == "visibility" {
			f.remote.repos[0].Private = false
		} else {
			f.remote.repos[0].DefaultBranch = "stable"
		}
		f.remote.mu.Unlock()
		f.register(71, "Atlas/Beacon", 200)
		current := f.state().project(t, "71-701")
		if change == "visibility" {
			before.DiscussionContext, before.MergedDiscussions = false, false
		}
		if current.Private || change == "branch" && current.Branch != "stable" ||
			current.PolicyRevision == before.PolicyRevision || !reflect.DeepEqual(current.Policy, before.Policy) {
			t.Fatalf("unexpected policy or revision after %s change", change)
		}
		checkSettingsConflict(t, f, edit)
		edit.PolicyRevision = current.PolicyRevision
		f.call(atlasSettings, edit, http.StatusOK)
		before = f.state().project(t, "71-701")
	}
}

func TestPublicProjectRetiresSignedReviewConsent(t *testing.T) {
	f := trustConsole(t, true, true)
	old := settingsEdit(f.state().project(t, "71-701"))
	if !old.Automatic || old.Polling || !old.AllowCommands {
		t.Fatal("expected signed reviews and commands")
	}
	setVisibility := func(private bool) ghProjectView {
		f.remote.mu.Lock()
		f.remote.repos[0].Private = private
		f.remote.mu.Unlock()
		f.register(71, "Atlas/Beacon", 200)
		return f.state().project(t, "71-701")
	}
	public := setVisibility(false)
	if public.Private || public.Automatic || public.AllowCommands || public.MapRefresh || public.Polling {
		t.Fatal("automatic review consent survived public registration")
	}
	checkSettingsConflict(t, f, old)
	for _, set := range []func(*Policy){
		func(p *Policy) { p.Automatic = true },
		func(p *Policy) { p.AllowCommands = true },
		func(p *Policy) { p.MapRefresh = true },
		func(p *Policy) { p.Automatic, p.Polling = true, true },
	} {
		req := settingsEdit(public)
		set(&req.Policy)
		f.call(atlasSettings, req, http.StatusConflict)
	}
	// Older catalogs could contain a dormant signed-review choice on a
	// public project. A restart must retire that choice as well.
	f.s.Close()
	legacy, err := load(f.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	legacy.project("71-701").Automatic = true
	if err := legacy.save(f.cfg.State); err != nil {
		t.Fatal(err)
	}
	f.open()
	clean := f.state().project(t, "71-701")
	if clean.Automatic || clean.PolicyRevision == public.PolicyRevision {
		t.Fatal("legacy public consent was preserved")
	}
	back := setVisibility(true)
	if !back.Private || back.Automatic || back.AllowCommands || back.MapRefresh || back.Polling {
		t.Fatal("visibility change silently restarted unattended reviews")
	}
	checkSettingsConflict(t, f, old)
}
