package recoveryproof_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/console"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

type inventory map[string][sha256.Size]byte

var shardName = regexp.MustCompile(`^[0-9a-f]{64}\.json$`)

func fresh(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	check(t, os.Chmod(dir, 0o700))
	state := filepath.Join(dir, "state")
	check(t, os.Mkdir(state, 0o700))
	return state
}

// Select the drill's required files only. In particular, never walk a source
// directory recursively or use an archive-derived path to choose an input.
func core(t *testing.T, state string) inventory {
	t.Helper()
	for _, dir := range []string{".", "memory", "webhooks"} {
		info, err := os.Lstat(filepath.Join(state, dir))
		check(t, err)
		if info.Mode() != fs.ModeDir|0o700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			t.Fatal("expected a private directory")
		}
	}
	entries, err := os.ReadDir(filepath.Join(state, "memory"))
	check(t, err)
	names := []string{"catalog.json", receiptPath}
	for _, item := range entries {
		if shardName.MatchString(item.Name()) {
			names = append(names, "memory/"+item.Name())
		}
	}
	if len(names) != 4 {
		t.Fatal("expected one project and one shared memory document")
	}
	out := inventory{}
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(state, name))
		check(t, err)
		stat := info.Sys().(*syscall.Stat_t)
		if info.Mode() != 0o600 || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
			t.Fatal("expected a private, single-link regular file")
		}
		out[name] = sha256.Sum256(read(t, state, name))
	}
	return out
}

// Copy only generated inputs. Check the entire new private tree before any
// writer opens it. This fixture is deliberately not an operator backup tool.
func clone(t *testing.T, source string, expected inventory, d *delivery) string {
	t.Helper()
	if !maps.Equal(core(t, source), expected) {
		t.Fatal("source drifted since the recovery point")
	}
	dst := fresh(t)
	for name := range expected {
		write(t, dst, name, read(t, source, name))
	}
	parent := filepath.Dir(dst)
	count := 0
	check(t, filepath.WalkDir(parent, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(parent, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			switch rel {
			case ".", "state", "state/memory", "state/webhooks":
			default:
				t.Fatal("excluded directory reached the copy")
			}
			return nil
		}
		name, ok := strings.CutPrefix(rel, "state/")
		sum, known := expected[name]
		if !ok || !known || !entry.Type().IsRegular() {
			t.Fatal("excluded path reached the copy")
		}
		original, err := os.Lstat(filepath.Join(source, name))
		if err != nil {
			return err
		}
		current, err := entry.Info()
		if err != nil {
			return err
		}
		if os.SameFile(original, current) {
			t.Fatal("copy aliases a source file")
		}
		body := read(t, dst, name)
		if sha256.Sum256(body) != sum {
			t.Fatal("restored digest mismatch")
		}
		for _, marker := range [][]byte{[]byte(excluded), d.key, d.body, []byte(strings.TrimPrefix(d.signature, "sha256="))} {
			if bytes.Contains(body, marker) {
				t.Fatal("excluded data reached the copy")
			}
		}
		count++
		return nil
	}))
	if count != len(expected) || !maps.Equal(core(t, dst), expected) {
		t.Fatal("incomplete restore or changed file metadata")
	}
	return dst
}

func verifyView(t *testing.T, v view) {
	t.Helper()
	if !v.System.Offline || v.System.GitHub || v.System.Active != 0 || v.System.Waiting != 0 {
		t.Fatal("restore unexpectedly enabled service access or queued work")
	}
	if len(v.Projects) != 3 || len(v.Runs) != 1 || v.Runs[0].Status != "completed" || v.Runs[0].FinishedAt == nil {
		t.Fatal("lost projects or finished history")
	}
	a, b, c := v.Projects[0], v.Projects[1], v.Projects[2]
	if a.Enabled || a.Gate != "high" || a.FeedbackSummary.Helpful != 1 || !b.Enabled || !c.Enabled {
		t.Fatal("lost pause, policy or finding feedback")
	}
	if len(a.Memories) != 2 || len(b.Memories) != 1 || len(c.Memories) != 0 {
		t.Fatal("wrong visibility across projects and installations")
	}
	local, shared := a.Memories[0], a.Memories[1]
	if local.Org || local.Status != memory.Pending || local.Text != noteText ||
		local.ExpiresAt.Sub(local.ConfirmedAt) != 14*24*time.Hour || !shared.Org ||
		shared.Status != memory.Active || b.Memories[0].ID != shared.ID {
		t.Fatal("restored memory lost evidence status, lifetime or scope")
	}
}

func TestRecoveryDrill(t *testing.T) {
	source := fresh(t)
	initial := seed(t, source)
	verifyView(t, initial)
	d := newDelivery(t)
	d.send(t, source, http.StatusAccepted)
	expected := core(t, source)
	backup := clone(t, source, expected, d)

	t.Run("independent restore and replay", func(t *testing.T) {
		state := clone(t, backup, expected, d)
		withConsole(t, state, func(s *session) {
			s.call("/api/discover", struct{}{}, http.StatusConflict)
			s.call("/api/projects/11-102/pulls", nil, http.StatusConflict)
			got := s.state()
			verifyView(t, got)
			if !reflect.DeepEqual(got, initial) {
				t.Fatal("stored dashboard data changed on restart")
			}
		})
		d.send(t, state, http.StatusNoContent)
		if d.calls != 1 {
			t.Fatal("the accepted delivery was admitted twice")
		}
	})

	t.Run("missing catalog starts empty", func(t *testing.T) {
		state := clone(t, backup, expected, d)
		check(t, os.Rename(filepath.Join(state, "catalog.json"), filepath.Join(state, "withheld")))
		withConsole(t, state, func(s *session) {
			s.call("/healthz", nil, http.StatusOK)
			v := s.state()
			if len(v.Projects) != 0 || len(v.Runs) != 0 {
				t.Fatal("a missing catalog did not start a fresh console")
			}
		})
	})

	t.Run("interrupted work stays canceled", func(t *testing.T) {
		state := clone(t, backup, expected, d)
		var db catalog
		check(t, json.Unmarshal(read(t, state, "catalog.json"), &db))
		for _, status := range []string{"running", "queued"} {
			db.Runs = append(db.Runs, console.Run{ID: status, ProjectID: "11-102", Repo: "east/invoice",
				Number: 2, CreatedAt: time.Now().UTC(), Outcome: review.Outcome{Status: status}})
		}
		write(t, state, "catalog.json", encode(t, db))
		var first []console.Run
		for range 2 {
			withConsole(t, state, func(s *session) {
				v := s.state()
				if v.System.Active != 0 || v.System.Waiting != 0 || len(v.Runs) != 3 || v.Runs[0].Status != "completed" {
					t.Fatal("unexpected work after restart")
				}
				for _, run := range v.Runs[1:] {
					if run.Status != "canceled" || run.FinishedAt == nil {
						t.Fatal("interrupted work was not canceled")
					}
				}
				if first != nil && !reflect.DeepEqual(first, v.Runs) {
					t.Fatal("cancellation did not persist")
				}
				first = v.Runs
			})
		}
	})

	t.Run("truncated catalog", func(t *testing.T) {
		state := clone(t, backup, expected, d)
		body := read(t, state, "catalog.json")
		truncated := body[:len(body)/2]
		write(t, state, "catalog.json", truncated)
		service, err := open(t, state)
		if service != nil {
			service.Close()
		}
		if err == nil || !bytes.Equal(read(t, state, "catalog.json"), truncated) {
			t.Fatal("invalid catalog accepted or replaced")
		}
	})

	t.Run("misplaced memory fails the authenticated state read", func(t *testing.T) {
		state := clone(t, backup, expected, d)
		files, err := os.ReadDir(filepath.Join(state, "memory"))
		check(t, err)
		write(t, state, "memory/"+files[0].Name(), read(t, state, "memory/"+files[1].Name()))
		withConsole(t, state, func(s *session) {
			s.call("/healthz", nil, http.StatusOK)
			w := s.call("/api/state", nil, http.StatusInternalServerError)
			if bytes.Contains(w.Body.Bytes(), []byte("Synthetic")) {
				t.Fatal("stored memory leaked into the error")
			}
		})
	})

	t.Run("damaged receipts", func(t *testing.T) {
		state := clone(t, backup, expected, d)
		write(t, state, receiptPath, []byte("["))
		_, err := webhook.OpenReplayStore(filepath.Join(state, receiptPath), webhook.DefaultReplayWindow)
		if !errors.Is(err, webhook.ErrReplayCorrupt) {
			t.Fatal("damaged receipts were not rejected")
		}
	})

	if !maps.Equal(core(t, source), expected) || !maps.Equal(core(t, backup), expected) {
		t.Fatal("drill changed the original recovery point")
	}
}
