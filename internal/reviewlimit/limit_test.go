package reviewlimit

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var instant = time.Date(2028, 2, 29, 8, 30, 0, 0, time.UTC)

func revision(n int) Key {
	return Key{Number: 7, Head: fmt.Sprintf("%040x", n)}
}

func assertDecision(t *testing.T, u Usage, now time.Time, limit int, key Key, want error) Usage {
	t.Helper()
	before := Usage{Day: u.Day, Keys: slices.Clone(u.Keys)}
	if err := u.Check(now, limit, key); !errors.Is(err, want) {
		t.Fatalf("check returned %v, want %v", err, want)
	}
	next, err := u.Spend(now, limit, key)
	if !errors.Is(err, want) {
		t.Fatalf("spend returned %v, want %v", err, want)
	}
	if !reflect.DeepEqual(u, before) {
		t.Fatal("decision mutated the input ledger")
	}
	if err != nil && !reflect.DeepEqual(next, before) {
		t.Fatal("failed decision changed the ledger")
	}
	if err == nil && next.Validate() != nil {
		t.Fatal("spend created an invalid ledger")
	}
	return next
}

func TestIdentityAndLimits(t *testing.T) {
	if Default != 4 || Max != 100 {
		t.Fatal("unexpected policy bounds")
	}
	var u Usage
	if u.Validate() != nil || u.Used(instant) != 0 {
		t.Fatal("a new project should start empty")
	}
	for _, limit := range []int{-1, 0, Max + 1} {
		assertDecision(t, u, instant, limit, revision(1), ErrInvalid)
	}
	other := revision(1)
	other.Number++
	// Same SHA on another PR and separate comments on the same PR are
	// independent requests. Redelivery of the same identity is free.
	for i, key := range []Key{revision(1), other, {Number: 7, CommentID: 1}, {Number: 8, CommentID: 1}} {
		u = assertDecision(t, u, instant, Default, key, nil)
		if u.Used(instant) != i+1 || u.Keys[i] != key {
			t.Fatal("lost a distinct identity or changed dispatch order")
		}
		assertDecision(t, u, instant, Default, key, ErrDuplicate)
	}
	assertDecision(t, u, instant, Default, Key{Number: 7, CommentID: 2}, ErrLimit)
	assertDecision(t, u, instant, 1, revision(3), ErrLimit)
	u = assertDecision(t, u, instant, Max, revision(2), nil)
	for i := 3; len(u.Keys) < Max; i++ {
		u = assertDecision(t, u, instant, Max, revision(i), nil)
	}
	assertDecision(t, u, instant, Max, revision(1), ErrDuplicate)
	assertDecision(t, u, instant, Max, revision(Max+1), ErrLimit)
}

func TestUTCResetAndClockRollback(t *testing.T) {
	midnight := time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC)
	local := midnight.Add(-time.Nanosecond).In(time.FixedZone("east", 9*60*60))
	var empty Usage
	if empty.ResetAt(local) != midnight {
		t.Fatal("reset depended on the caller's local zone")
	}
	u := assertDecision(t, empty, local, 1, revision(1), nil)
	if u.Day != "2028-02-29" || u.Used(local) != 1 || u.ResetAt(local) != midnight {
		t.Fatal("leap day must stay active through its final nanosecond UTC")
	}
	assertDecision(t, u, local, 1, revision(2), ErrLimit)
	earlier := instant.Add(-24 * time.Hour)
	assertDecision(t, u, earlier, 1, revision(1), ErrClock)
	if u.Used(earlier) != 1 || u.ResetAt(earlier) != midnight {
		t.Fatal("clock rollback appeared to release a slot")
	}
	assertDecision(t, empty, time.Time{}, Default, revision(1), ErrClock)
	west := midnight.In(time.FixedZone("west", -5*60*60))
	if u.Used(west) != 0 || u.ResetAt(west) != midnight.AddDate(0, 0, 1) {
		t.Fatal("failed to reset at UTC midnight")
	}
	next := assertDecision(t, u, west, 1, revision(1), nil)
	if next.Day != "2028-03-01" || len(next.Keys) != 1 || u.Day != "2028-02-29" {
		t.Fatal("lazy reset did not create exactly one fresh key")
	}
	// Advance the UTC calendar. In the western zone the instant is still
	// February 29, and adding local calendar years would roll it to March 2 UTC.
	later := midnight.AddDate(2, 0, 0).In(west.Location())
	next = assertDecision(t, next, later, 1, revision(2), nil)
	if next.Day != "2030-03-01" || !slices.Equal(next.Keys, []Key{revision(2)}) {
		t.Fatal("old persisted keys survived a long gap")
	}
}

func TestInvalidRecordsAndKeys(t *testing.T) {
	const day = "2028-02-29"
	if !(Usage{Day: "invalid"}).ResetAt(instant).IsZero() {
		t.Fatal("a malformed day should not advertise a reset")
	}
	for _, key := range []Key{
		{}, {Number: 1}, {Number: -1, CommentID: 3}, {Number: 0, Head: revision(1).Head},
		{Number: 1, CommentID: -1}, {Number: 1, Head: revision(1).Head, CommentID: -1},
		{Number: 1, Head: revision(1).Head, CommentID: 1}, {Number: 1, Head: strings.Repeat("0", 40)},
		{Number: 1, Head: strings.Repeat("a", 39)}, {Number: 1, Head: strings.Repeat("a", 64)},
		{Number: 1, Head: strings.Repeat("A", 40)}, {Number: 1, Head: strings.Repeat("a", 39) + "g"},
	} {
		assertDecision(t, Usage{}, instant, Default, key, ErrInvalid)
		if !errors.Is((Usage{Day: day, Keys: []Key{key}}).Validate(), ErrInvalid) {
			t.Fatal("accepted a malformed persisted identity")
		}
	}
	oversized := make([]Key, Max+1)
	for i := range oversized {
		oversized[i] = revision(i + 1)
	}
	for _, u := range []Usage{
		{Day: day}, {Keys: []Key{revision(1)}}, {Day: "2028-02-30", Keys: []Key{revision(1)}},
		{Day: "2028-2-09", Keys: []Key{revision(1)}}, {Day: "2028-02-29T00:00:00Z", Keys: []Key{revision(1)}},
		{Day: day, Keys: oversized}, {Day: day, Keys: []Key{revision(1), revision(2), revision(1)}},
	} {
		if !errors.Is(u.Validate(), ErrInvalid) {
			t.Fatal("malformed ledger passed validation")
		}
		// A date transition cannot hide malformed persisted evidence.
		assertDecision(t, u, instant.AddDate(1, 0, 0), Default, revision(3), ErrInvalid)
	}
}

func TestPersistenceAndCopyOnWrite(t *testing.T) {
	all := []Key{revision(1), {Number: 7, CommentID: 65}, revision(99)}
	u := Usage{Day: "2028-02-29", Keys: all[:2]}
	data, err := json.Marshal(u)
	const want = `{"day":"2028-02-29","keys":[{"number":7,"head":"0000000000000000000000000000000000000001"},{"number":7,"commentId":65}]}`
	if err != nil || string(data) != want {
		t.Fatal("unexpected persisted representation")
	}
	var restored Usage
	if json.Unmarshal(data, &restored) != nil || restored.Validate() != nil || !reflect.DeepEqual(restored, u) {
		t.Fatal("failed to reload previously spent keys")
	}
	assertDecision(t, restored, instant, Default, revision(1), ErrDuplicate)
	next := assertDecision(t, u, instant, Default, revision(3), nil)
	if all[2] != revision(99) {
		t.Fatal("spend wrote through the input slice's spare capacity")
	}
	next.Keys[0] = revision(4)
	u.Keys[1].CommentID = 97
	if u.Keys[0] != revision(1) || next.Keys[1].CommentID != 65 {
		t.Fatal("successful states share mutable storage")
	}
}

func TestConcurrentSnapshotsRemainIndependent(t *testing.T) {
	// Multiple read-side calculations may share the same immutable catalog.
	// Only a caller holding its admission lock can commit a calculated result.
	keys := make([]Key, 1, Max)
	keys[0] = revision(1)
	u := Usage{Day: "2028-02-29", Keys: keys}
	var wg sync.WaitGroup
	for i := 2; i <= Max; i++ {
		wg.Go(func() {
			key := revision(i)
			next, err := u.Spend(instant, 2, key)
			if err != nil || !slices.Equal(next.Keys, []Key{revision(1), key}) {
				t.Error("independent calculations shared a pending key")
			}
		})
	}
	wg.Wait()
	if keys[:2][1] != (Key{}) || u.Used(instant) != 1 {
		t.Fatal("a read-side calculation wrote to the catalog")
	}
}

func BenchmarkSpendFinalSlot(b *testing.B) {
	u := Usage{Day: "2028-02-29", Keys: make([]Key, Max-1)}
	for i := range u.Keys {
		u.Keys[i] = revision(i + 1)
	}
	key := revision(Max)
	b.ReportAllocs()
	for b.Loop() {
		next, err := u.Spend(instant, Max, key)
		if err != nil || len(next.Keys) != Max {
			b.Fatal("expected to admit the last distinct revision")
		}
	}
}
