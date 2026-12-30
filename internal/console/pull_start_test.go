package console

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/reviewlimit"
	"github.com/anemos-labs/argus/internal/watchstate"
)

func TestStartHintScope(t *testing.T) {
	now := time.Date(2026, 1, 4, 23, 59, 59, 0, time.UTC)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	p := Project{ID: "71-701", Private: true, Policy: Policy{Enabled: true, Automatic: true, Polling: true}}
	var ledger watchstate.State
	if fresh, err := ledger.Reserve(19, a); err != nil || !fresh {
		t.Fatal("fixture receipt")
	}
	var u reviewlimit.Usage
	for _, k := range []reviewlimit.Key{{Number: 20, Head: b}, {Number: 19, CommentID: 8}} {
		var err error
		if u, err = u.Spend(now, 2, k); err != nil {
			t.Fatal(err)
		}
	}
	db := catalog{Watches: map[string]watchstate.State{p.ID: ledger},
		AutomaticUsage: map[string]reviewlimit.Usage{p.ID: u}}
	want := func(n int, head string, trusted bool, expected string) {
		t.Helper()
		if got := db.startHint(p, n, head, trusted, now); got != expected {
			t.Errorf("PR %d start hint = %q, want %q", n, got, expected)
		}
	}
	want(19, strings.ToUpper(a), true, "recorded")
	want(19, a, false, "preview")
	want(19, b, true, "") // A command doesn't consume the automatic start for this head.
	want(20, a, true, "")
	want(20, b, true, "started")
	want(20, strings.Repeat("a", 64), true, "preview")
	p.ID = "71-702"
	want(20, b, true, "")
	want(19, a, true, "")
	p.ID, p.Polling = "71-701", false
	want(19, a, true, "")
	want(20, b, true, "started")
	p.Enabled = false
	want(20, b, true, "")
	p.Enabled, p.Automatic = true, false
	want(20, b, false, "")
	p.Automatic, p.Private = true, false
	want(20, b, true, "")
	p.Private = true
	now = now.Add(time.Second)
	want(20, b, true, "")
}

func TestStartHintRecheckedAtPreview(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	cfg := f.state().project(t, "71-701").Policy
	cfg.Automatic = true
	f.call(atlasAPI+"settings", cfg, 200)
	raw := f.call(atlasAPI+"pulls", nil, 200)
	var list pullList
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Pulls) != 1 || list.Pulls[0].ReviewStart != "preview" ||
		bytes.Contains(raw, []byte("private-fixture-")) {
		t.Fatal("expected a generic hint on a listing without author membership")
	}
	v := f.preview(atlasAPI, 701)
	if v.ReviewStart != "" || v.Restricted || !v.Allowed || v.Head == list.Pulls[0].Head {
		t.Fatal("preview reused a listing hint after the commit and membership changed")
	}
	f.call(atlasAPI+"run", map[string]any{"number": 701, "reviewStart": "started", "permit": v.Permit}, 400)
	if len(f.state().Runs) != 0 {
		t.Fatal("a hint started a review")
	}
}
