package memoryproof

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/anemos-labs/argus/internal/memory"
)

func health(t *testing.T, s *memory.Store, want memory.HealthSummary) {
	t.Helper()
	entries, err := s.List(project)
	if err != nil {
		t.Fatal(err)
	}
	if got := memory.Health(entries, time.Now()); got != want {
		t.Fatalf("health at %v: got %+v, want %+v", time.Now(), got, want)
	}
}

func TestConfirmationClock(t *testing.T) {
	h := newHistory(t)
	dir := filepath.Join(t.TempDir(), "store")
	// Advance virtual time only. No stored timestamps or process clocks are
	// patched. All observations go through the public store and health APIs.
	synctest.Test(t, func(t *testing.T) {
		const day = 24 * time.Hour
		origin := time.Now().UTC()
		advance := func(offset time.Duration) {
			t.Helper()
			time.Sleep(time.Until(origin.Add(offset)))
			if !time.Now().Equal(origin.Add(offset)) {
				t.Fatal("unexpected virtual clock advance")
			}
		}
		s := open(t, dir)
		short := add(t, s, project, memory.Input{Text: "daily", Paths: []string{"a/rate"}, TTLDays: 1})
		long := add(t, s, project, memory.Input{Text: "monthly", Paths: []string{"a/rate", "f/view"}})
		policy := add(t, s, project, memory.Input{Text: "shared", TTLDays: 2, Org: true})
		if short.ExpiresAt != origin.Add(day) || policy.ExpiresAt != origin.Add(2*day) || long.ExpiresAt != origin.Add(30*day) {
			t.Fatal("expiry must follow human confirmation")
		}
		health(t, s, memory.HealthSummary{Pending: 2, Active: 1, Shared: 1, EvidencePaths: 2, NextExpiry: policy.ExpiresAt})
		first := validate(t, s, project, h, "initial")
		expectPrompt(t, first, "daily", "monthly", "shared")

		advance(time.Hour - time.Nanosecond)
		validate(t, s, project, h, "initial")
		if list(t, open(t, dir), project)["daily"].VerifiedAt != origin {
			t.Fatal("same-revision timestamp advanced within the first hour")
		}
		advance(time.Hour)
		validate(t, open(t, dir), project, h, "initial")
		if list(t, s, project)["daily"].VerifiedAt != origin.Add(time.Hour) {
			t.Fatal("missing hourly refresh")
		}
		current(t, s, project, h.tips["initial"], first, true)
		advance(18*time.Hour - time.Nanosecond)
		want := memory.HealthSummary{Active: 3, Shared: 1, EvidencePaths: 2, NextExpiry: short.ExpiresAt}
		health(t, s, want)
		advance(18 * time.Hour)
		want.ExpiringSoon = 1
		health(t, s, want)
		advance(day - time.Nanosecond)
		current(t, s, project, h.tips["initial"], first, true)
		advance(day)
		current(t, s, project, h.tips["initial"], first, false)
		s = open(t, dir)
		second := validate(t, s, project, h, "initial")
		expectPrompt(t, second, "monthly", "shared")
		if second.Expired != 1 {
			t.Fatal("machine refresh extended a human confirmation")
		}
		advance(2 * day)
		current(t, s, project, h.tips["initial"], second, false)
		third := validate(t, s, project, h, "initial")
		expectPrompt(t, third, "monthly")
		advance(9*day - time.Nanosecond)
		want = memory.HealthSummary{Active: 1, Expired: 2, Shared: 1, EvidencePaths: 2, NextExpiry: long.ExpiresAt}
		health(t, s, want)
		advance(9 * day)
		want.VerificationDue = 1
		health(t, open(t, dir), want)
		advance(23 * day)
		want.ExpiringSoon = 1
		health(t, s, want)
		validate(t, s, project, h, "initial")
		want.VerificationDue = 0
		health(t, s, want)
		current(t, s, project, h.tips["initial"], third, true)
		advance(30 * day)
		s = open(t, dir)
		current(t, s, project, h.tips["initial"], third, false)
		expectPrompt(t, validate(t, s, project, h, "initial"))
		health(t, s, memory.HealthSummary{Expired: 3, Shared: 1})

		daily, err := s.Reconfirm(project, short.ID)
		if err != nil || daily.Status != memory.Pending || daily.ExpiresAt != origin.Add(31*day) ||
			daily.ConfirmedAt != origin.Add(30*day) || daily.CreatedAt != origin ||
			!daily.VerifiedAt.IsZero() || daily.BaseSHA != "" || len(daily.Evidence) != 0 {
			t.Fatalf("expected a fresh pending confirmation: %+v, %v", daily, err)
		}
		org, err := s.Reconfirm(project, policy.ID)
		if err != nil || org.Status != memory.Active || org.ExpiresAt != origin.Add(32*day) || org.VerifiedAt != org.ConfirmedAt {
			t.Fatalf("expected an immediate policy renewal: %+v, %v", org, err)
		}
		health(t, s, memory.HealthSummary{Pending: 1, Expired: 1, Active: 1, Shared: 1, EvidencePaths: 1, NextExpiry: org.ExpiresAt})
		renewed := validate(t, open(t, dir), project, h, "main")
		expectPrompt(t, renewed, "daily", "shared")
		if renewed.Expired != 1 || renewed.Stale != 0 {
			t.Fatal("renewal of one note changed another")
		}
	})
}

func TestRenewalAtSameClockReading(t *testing.T) {
	h := newHistory(t)
	for _, in := range []memory.Input{{Text: "project", Paths: []string{"a/rate"}}, {Text: "policy", Org: true}} {
		t.Run(in.Text, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "store")
			synctest.Test(t, func(t *testing.T) {
				s := open(t, dir)
				e := add(t, s, project, in)
				before := validate(t, s, project, h, "initial")
				if _, err := s.Reconfirm(project, e.ID); err != nil {
					t.Fatal(err)
				}
				s = open(t, dir)
				after := validate(t, s, project, h, "initial")
				if before.Context != after.Context || before.Included != 1 {
					t.Fatal("this check requires identical prompts")
				}
				current(t, s, project, h.tips["initial"], after, true)
				current(t, s, project, h.tips["initial"], before, false)
			})
		})
	}
}
