package webhook

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func privateReplayDir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openReceipts(t testing.TB, path string) *ReplayStore {
	t.Helper()
	store, err := OpenReplayStore(path, DefaultReplayWindow)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func diskRows(t testing.TB, path string) []diskReceipt {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []diskReceipt
	if err := json.Unmarshal(raw, &rows); err != nil || rows == nil {
		t.Fatal("receipt file was incomplete")
	}
	return rows
}

func TestReplayRestartAndPrivacy(t *testing.T) {
	path := filepath.Join(privateReplayDir(t), "state", "receipts.json")
	calls := 0
	admit := func(Job) bool { calls++; return true }
	h := &Handler{Secret: []byte("s"), Bot: "argus", Replay: openReceipts(t, path),
		Admit: admit, Cancel: func(Job) { calls++ }, Push: admit}
	cases := []struct{ event, body string }{
		{"pull_request", fmt.Sprintf(prEvent, "opened", "false")},
		{"pull_request", fmt.Sprintf(prEvent, "closed", "false")},
		{"issue_comment", `{"action":"created","installation":{"id":7},"repository":{"id":22,"full_name":"o/r"},"issue":{"number":12,"pull_request":{}},"comment":{"id":27,"body":"@argus review private example","author_association":"OWNER","user":{"type":"User"}}}`},
		{"push", fmt.Sprintf(`{"installation":{"id":7},"repository":{"id":22,"full_name":"o/r","default_branch":"main"},"ref":"refs/heads/main","after":%q}`, validHead)},
	}
	for _, tc := range cases {
		if deliver(h, tc.event, tc.body, "original-delivery").Code != http.StatusAccepted {
			t.Fatalf("initial %s event refused", tc.event)
		}
	}
	if calls != len(cases) {
		t.Fatal("unexpected original delivery count")
	}
	h.Replay = openReceipts(t, path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		if deliver(h, tc.event, tc.body, "changed-delivery").Code != http.StatusNoContent {
			t.Fatal("restart did not suppress duplicate")
		}
		if bytes.Contains(data, []byte(strings.TrimPrefix(sign("s", tc.body), "sha256="))) {
			t.Fatal("a usable delivery signature reached disk")
		}
	}
	if calls != len(cases) {
		t.Fatal("a callback ran twice")
	}
	for _, sensitive := range []string{"original-delivery", "changed-delivery", validHead, "o/r", "argus", "private example", "pull_request", "main"} {
		if bytes.Contains(data, []byte(sensitive)) {
			t.Fatal("unexpected payload or header retained")
		}
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal("receipt file does not have private permissions")
	}
	if rows := diskRows(t, path); len(rows) != len(cases) {
		t.Fatalf("got %d receipts", len(rows))
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Fatal("temporary files remained after successful admission")
	}
}

func TestRefusedWorkSurvivesRestartAsRetryable(t *testing.T) {
	body := fmt.Sprintf(prEvent, "opened", "false")
	path := filepath.Join(privateReplayDir(t), "receipts.json")
	attempts := 0
	h := &Handler{Secret: []byte("s"), Replay: openReceipts(t, path), Admit: func(Job) bool {
		attempts++
		return attempts > 1
	}}
	if got := deliver(h, "pull_request", body, "retry"); got.Code != 503 || got.Header().Get("Retry-After") == "" {
		t.Fatal("failed admission was acknowledged")
	}
	if len(diskRows(t, path)) != 0 {
		t.Fatal("rejected delivery received a durable receipt")
	}
	h.Replay = openReceipts(t, path)
	if deliver(h, "pull_request", body, "retry").Code != 202 || attempts != 2 {
		t.Fatal("refused delivery was not retryable")
	}
	h.Replay = openReceipts(t, path)
	if deliver(h, "pull_request", body, "retry").Code != 204 || attempts != 2 {
		t.Fatal("successful retry was not durable")
	}
}

func TestUnavailableStorageBeforeAdmission(t *testing.T) {
	dir := filepath.Join(privateReplayDir(t), "state")
	path := filepath.Join(dir, "receipts.json")
	h := &Handler{Secret: []byte("s"), Replay: openReceipts(t, path)}
	var calls int
	h.Admit = func(Job) bool { calls++; return true }
	if err := os.Rename(dir, dir+"-offline"); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(prEvent, "opened", "false")
	if deliver(h, "pull_request", body, "").Code != 503 || calls != 0 {
		t.Fatal("admitted work while storage was unavailable")
	}
	if err := os.Rename(dir+"-offline", dir); err != nil {
		t.Fatal(err)
	}
	if deliver(h, "pull_request", body, "").Code != 202 || calls != 1 {
		t.Fatal("could not retry after recovery")
	}
}

func TestStorageFailureAfterAdmission(t *testing.T) {
	dir := privateReplayDir(t)
	path := filepath.Join(dir, "private-receipts.json")
	old := filepath.Join(dir, "previous")
	body := fmt.Sprintf(prEvent, "opened", "false")
	other := fmt.Sprintf(prEvent, "reopened", "false")
	var logs bytes.Buffer
	calls := 0
	h := &Handler{Secret: []byte("s"), Replay: openReceipts(t, path),
		Log: slog.New(slog.NewJSONHandler(&logs, nil)),
		Admit: func(Job) bool {
			calls++
			// Simulate losing the destination between acceptance and rename.
			if err := os.Rename(path, old); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			return true
		}}
	for _, delivery := range []string{body, body, other} {
		res := deliver(h, "pull_request", delivery, "untrusted-header")
		if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") == "" {
			t.Fatal("failed save silently acknowledged")
		}
	}
	if calls != 1 || len(diskRows(t, old)) != 0 {
		t.Fatal("failed commit repeated the admission or modified previous state")
	}
	if strings.Contains(logs.String(), path) || strings.Contains(logs.String(), validHead) || strings.Contains(logs.String(), "untrusted-header") {
		t.Fatal("sensitive data in storage error")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, path); err != nil {
		t.Fatal(err)
	}
	if deliver(h, "pull_request", body, "").Code != 204 || calls != 1 {
		t.Fatal("retry should flush the receipt and skip re-admission")
	}
	h.Replay = openReceipts(t, path)
	if deliver(h, "pull_request", body, "").Code != 204 || calls != 1 {
		t.Fatal("recovered receipt lost during restart")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("temporary file left after failed commit")
	}
}

func TestStoreRejectsMalformedOrUnprotectedState(t *testing.T) {
	if _, err := OpenReplayStore("", 1); !errors.Is(err, ErrReplayConfig) {
		t.Fatal("missing path accepted")
	}
	if _, err := OpenReplayStore("unused", 0); !errors.Is(err, ErrReplayConfig) {
		t.Fatal("invalid expiration window accepted")
	}
	key := strings.Repeat("a", 64)
	row := fmt.Sprintf(`{"digest":"%s","expires":"2026-12-01T00:00:00Z"}`, key)
	for _, invalid := range []string{
		"", "{", "null", "{}", "[] {}", "[{}]", "[" + row + "," + row + "]",
		"[" + strings.Replace(row, key, "short", 1) + "]",
		"[" + strings.Replace(row, key, strings.Repeat("z", 64), 1) + "]",
		"[" + strings.Replace(row, "}", `,"private":"data"}`, 1) + "]",
		strings.Repeat(" ", maxReceiptFile+1),
	} {
		path := filepath.Join(privateReplayDir(t), "bad.json")
		if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenReplayStore(path, time.Hour); !errors.Is(err, ErrReplayCorrupt) {
			t.Fatal("corrupt state not rejected")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
			t.Fatal("malformed file overwritten")
		}
	}
	dir := privateReplayDir(t)
	path := filepath.Join(dir, "public.json")
	if os.WriteFile(path, []byte("[]"), 0o600) != nil || os.Chmod(path, 0o644) != nil {
		t.Fatal("fixture permissions")
	}
	if _, err := OpenReplayStore(path, time.Hour); !errors.Is(err, ErrReplayConfig) {
		t.Fatal("unprotected file accepted")
	}
	link := filepath.Join(dir, "other.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReplayStore(link, time.Hour); !errors.Is(err, ErrReplayConfig) {
		t.Fatal("symlink accepted")
	}
}

func TestReplayPruningAndWindow(t *testing.T) {
	path := filepath.Join(privateReplayDir(t), "receipts.json")
	past := time.Now().Add(-time.Minute).UTC()
	future := time.Now().Add(48 * time.Hour).UTC()
	rows := []diskReceipt{{strings.Repeat("a", 64), past}, {strings.Repeat("b", 64), future}}
	data, err := json.Marshal(rows)
	if err != nil || os.WriteFile(path, data, 0o600) != nil {
		t.Fatal("fixture write")
	}
	start := time.Now()
	store, err := OpenReplayStore(path, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	saved := diskRows(t, path)
	if len(saved) != 1 || saved[0].Digest != rows[1].Digest || saved[0].Expires.Before(start.Add(time.Hour)) ||
		saved[0].Expires.After(time.Now().Add(time.Hour)) {
		t.Fatal("expired receipts retained or new window ignored")
	}
	// The cache must prune in expiration order even if callbacks finish
	// with timestamps different from the mutex acquisition order.
	var early, late digest
	early[0], late[0] = 1, 2
	now := time.Now()
	c := &store.cache
	for _, receipt := range []receipt{{late, now.Add(2 * time.Hour)}, {early, now.Add(time.Hour)}} {
		a, first, err := c.begin(receipt.key, now)
		if err != nil || !first || c.finish(receipt.key, a, true, receipt.expires.Add(-time.Hour)) != nil {
			t.Fatal("failed to persist receipt")
		}
	}
	if c.seen(early, now.Add(time.Hour)) || !c.seen(late, now.Add(time.Hour)) {
		t.Fatal("wrong expiration boundary")
	}
}

func TestReceiptFileBound(t *testing.T) {
	path := filepath.Join(privateReplayDir(t), "receipts.json")
	s := openReceipts(t, path)
	end := time.Now().Add(time.Hour).UTC()
	for i := range replayLimit + 1 {
		var k digest
		binary.BigEndian.PutUint64(k[:], uint64(i))
		s.cache.remember(k, end.Add(time.Duration(i)))
	}
	if err := s.cache.file.save(s.cache.order, nil); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() > maxReceiptFile {
		t.Fatal("receipt file exceeded its own read limit")
	}
	s = openReceipts(t, path)
	if len(s.cache.order) != replayLimit || s.cache.seen(digest{}, time.Now()) {
		t.Fatal("wrong count or eviction after restart")
	}
}

func TestConcurrentSharedReplayStore(t *testing.T) {
	path := filepath.Join(privateReplayDir(t), "receipts.json")
	store := openReceipts(t, path)
	var calls atomic.Int32
	handlers := []*Handler{
		{Secret: []byte("s"), Replay: store},
		{Secret: []byte("s"), Replay: store},
	}
	for _, h := range handlers {
		h.Admit = func(Job) bool { calls.Add(1); return true }
	}
	const count = 40
	body := func(i int) string {
		return strings.Replace(fmt.Sprintf(prEvent, "opened", "false"), `"number":12`, fmt.Sprintf(`"number":%d`, i+1), 1)
	}
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			for j := i / 2; j < count; j += 4 {
				code := deliver(handlers[i%2], "pull_request", body(j), fmt.Sprint(i)).Code
				if code != 202 && code != 204 {
					t.Errorf("unexpected response %d", code)
				}
				data, err := os.ReadFile(path)
				if err != nil || !json.Valid(data) {
					t.Error("reader saw partial receipt file")
				}
			}
		})
	}
	group.Wait()
	if calls.Load() != count || len(diskRows(t, path)) != count {
		t.Fatal("lost receipt or duplicate admission")
	}
	restarted := &Handler{Secret: []byte("s"), Replay: openReceipts(t, path)}
	for i := range count {
		if deliver(restarted, "pull_request", body(i), "").Code != 204 {
			t.Fatal("committed receipt missing")
		}
	}
}

// BenchmarkReplayCommit measures a complete replacement including file and
// directory synchronization, independent of the queue or provider.
func BenchmarkReplayCommit(b *testing.B) {
	for _, size := range []int{1, 256, replayLimit} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			s := openReceipts(b, filepath.Join(privateReplayDir(b), "receipts.json"))
			now := time.Now()
			for i := 1; i < size; i++ {
				var k digest
				binary.BigEndian.PutUint64(k[:], uint64(i))
				s.cache.remember(k, now.Add(time.Hour))
			}
			s.cache.remember(digest{}, now.Add(time.Hour))
			b.ReportAllocs()
			for b.Loop() {
				if err := s.cache.file.save(s.cache.order, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestPanicReleasesAdmission(t *testing.T) {
	path := filepath.Join(privateReplayDir(t), "receipts.json")
	body := fmt.Sprintf(prEvent, "opened", "false")
	h := &Handler{Secret: []byte("s"), Replay: openReceipts(t, path),
		Admit: func(Job) bool { panic("fixture") }}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("test callback did not run")
			}
		}()
		deliver(h, "pull_request", body, "")
	}()
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Fatal("failed callback retained a temporary file")
	}
	h.Admit = func(Job) bool { return true }
	if deliver(h, "pull_request", body, "").Code != 202 {
		t.Fatal("old admission blocked retry")
	}
}
