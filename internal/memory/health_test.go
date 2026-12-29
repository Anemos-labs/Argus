package memory

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHealthRemindersAndBoundaryTimes(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	makeEntry := func(status string, days int, left, checked time.Duration, paths ...string) Entry {
		until := now.Add(left)
		return Entry{
			Input:       Input{Org: len(paths) == 0, Paths: paths, TTLDays: days},
			ConfirmedAt: until.Add(-time.Duration(days) * 24 * time.Hour),
			ExpiresAt:   until, VerifiedAt: now.Add(-checked), Status: status,
		}
	}
	entries := []Entry{
		makeEntry(Active, 30, 7*24*time.Hour, 7*24*time.Hour, "first", "shared"),
		makeEntry(Active, 1, 6*time.Hour+time.Nanosecond, time.Hour, "shared", "second"),
		makeEntry(Active, 1, 6*time.Hour, 18*time.Hour),
		makeEntry(Pending, 2, 5*time.Hour, 0, "pending", "shared"),
		makeEntry(Stale, 2, 12*time.Hour, 24*time.Hour, "stale"),
		makeEntry(Active, 1, 0, 2*time.Hour, "expired"),
		makeEntry(Expired, 30, -time.Hour, 31*24*time.Hour),
	}
	want := HealthSummary{
		Active: 3, Pending: 1, Stale: 1, Expired: 2, ExpiringSoon: 2,
		VerificationDue: 1, EvidencePaths: 4, Shared: 2, NextExpiry: now.Add(6 * time.Hour),
	}
	if got := Health(entries, now); !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected health %+v, want %+v", got, want)
	}
	if got := Health(entries, now.Add(time.Nanosecond)); got.ExpiringSoon != 3 {
		t.Fatalf("missed short TTL reminder: %+v", got)
	}
	if entries[5].Status != Active {
		t.Fatal("health mutated a dashboard snapshot")
	}
	if empty := Health(entries, now.Add(8*24*time.Hour)); empty.Active != 0 ||
		empty.Expired != len(entries) || empty.EvidencePaths != 0 || !empty.NextExpiry.IsZero() {
		t.Fatalf("expired entries still have active health: %+v", empty)
	}
	if raw, err := json.Marshal(Health(nil, now)); err != nil || strings.Contains(string(raw), "nextExpiry") {
		t.Fatal("empty summary includes a misleading expiry date")
	}
}
