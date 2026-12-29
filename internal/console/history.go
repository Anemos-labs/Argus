package console

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
)

const (
	historyLimit      = 24
	historyMaxBytes   = 4 << 20
	historyRecordSize = historyMaxBytes + 1024
)

var errHistoryStorage = errors.New("evaluation history unavailable")

type historyList struct {
	Items    []historyItem `json:"items"`
	Limit    int           `json:"limit"`
	MaxBytes int           `json:"maxBytes"`
	Skipped  int           `json:"skipped"`
}

type historyItem struct {
	SavedAt     *time.Time      `json:"savedAt,omitempty"`
	ID          string          `json:"id"`
	Source      string          `json:"source"`
	Retained    bool            `json:"retained"`
	Splits      []string        `json:"splits"`
	Assessment  string          `json:"assessment"`
	Protocol    string          `json:"protocol"`
	Model       string          `json:"model"`
	Effort      string          `json:"effort"`
	Version     string          `json:"sleipnir_version"`
	Runtime     string          `json:"runtime,omitempty"`
	GeneratedAt time.Time       `json:"generated_at"`
	Corpus      string          `json:"corpus"`
	PlanID      string          `json:"plan_id"`
	Planned     int             `json:"planned"`
	Completed   int             `json:"completed"`
	Failed      int             `json:"failed"`
	Retries     int             `json:"retries"`
	Configs     []bench.Metrics `json:"configs"`
}

func historyRow(id, source string, retained bool, s bench.Summary) historyItem {
	row := historyItem{
		ID: id, Source: source, Retained: retained,
		Assessment: s.Assessment, Protocol: s.Protocol, Model: s.Model, Effort: s.Effort, Version: s.Version, Runtime: s.Runtime,
		GeneratedAt: s.GeneratedAt, Corpus: s.Corpus, PlanID: s.PlanID, Planned: s.Planned,
		Completed: s.Completed, Failed: s.Failed, Retries: s.Retries, Configs: s.Configs,
	}
	for _, b := range s.Breakdown {
		if !slices.Contains(row.Splits, b.Split) {
			row.Splits = append(row.Splits, b.Split)
		}
	}
	slices.Sort(row.Splits)
	return row
}

// Only the server sets the origin and recording time. Eviction cannot be
// influenced by changing the generated_at timestamp inside an uploaded report.
type historyRecord struct {
	Version int             `json:"version"`
	Source  string          `json:"source"`
	SavedAt time.Time       `json:"savedAt"`
	ID      string          `json:"id"`
	Summary json.RawMessage `json:"summary"`
}

func historyID(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// The plan ID can recur across repeated experiments. Hash the validated
// aggregate itself to distinguish observations and deduplicate reimports.
func historyJSON(s bench.Summary) ([]byte, error) {
	s.GeneratedAt = s.GeneratedAt.UTC()
	b, err := json.Marshal(s)
	if err != nil || len(b) > historyMaxBytes {
		return nil, errHistoryStorage
	}
	return b, nil
}

type historyStore struct {
	root   *os.Root
	lock   *os.File
	cache  *[historyLimit]*historyEntry
	buffer []byte
}

// Keep only validated aggregate data. Recheck file permissions and content
// on every poll. A metadata-only cache would miss an in-place modification.
type historyEntry struct {
	digest [sha256.Size]byte
	record historyRecord
	report bench.Summary
}

func (h *historyStore) close() {
	h.lock.Close()
	h.root.Close()
}

// Keep a fixed number of known filenames. An ID from an HTTP request never
// becomes a path, and unrelated files or directories are never enumerated.
func (e *Evaluator) openHistory(write bool) (*historyStore, error) {
	if e.dir == "" {
		return nil, errHistoryStorage
	}
	if write {
		if err := os.MkdirAll(e.dir, 0o700); err != nil {
			return nil, errHistoryStorage
		}
	}
	if err := evaluationDirectory(e.dir); err != nil {
		return nil, err
	}
	parent, err := os.OpenRoot(e.dir)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if write {
		err := parent.Mkdir("history", 0o700)
		if err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errHistoryStorage
		}
		if err == nil {
			// Make the new directory itself durable before its first slot
			// can authorize replacement of the only live report.
			dir, err := parent.Open(".")
			if err != nil {
				return nil, errHistoryStorage
			}
			err = dir.Sync()
			dir.Close()
			if err != nil {
				return nil, errHistoryStorage
			}
		}
	}
	info, err := parent.Lstat("history")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, errHistoryStorage
	}
	root, err := parent.OpenRoot("history")
	if err != nil {
		return nil, errHistoryStorage
	}
	lock, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, errHistoryStorage
	}
	mode := syscall.LOCK_SH
	if write {
		mode = syscall.LOCK_EX
	}
	h := &historyStore{root: root, lock: lock, cache: &e.historyCache}
	actual, err := lock.Stat()
	if err != nil || !os.SameFile(info, actual) || syscall.Flock(int(lock.Fd()), mode|syscall.LOCK_NB) != nil {
		h.close()
		return nil, errHistoryStorage
	}
	return h, nil
}

func historyName(slot int) string { return fmt.Sprintf("%02d.json", slot) }

func (h *historyStore) read(slot int) (historyRecord, bench.Summary, error) {
	var record historyRecord
	var empty bench.Summary
	name := historyName(slot)
	info, err := h.root.Lstat(name)
	if err != nil {
		return record, empty, err
	}
	if info.Mode() != 0o600 || info.Size() <= 0 || info.Size() > historyRecordSize {
		return record, empty, errHistoryStorage
	}
	file, err := h.root.Open(name)
	if err != nil {
		return record, empty, errHistoryStorage
	}
	defer file.Close()
	fresh, err := file.Stat()
	if err != nil || !os.SameFile(info, fresh) || fresh.Mode() != 0o600 || fresh.Size() != info.Size() {
		return record, empty, errHistoryStorage
	}
	if cap(h.buffer) < int(info.Size()) {
		h.buffer = make([]byte, info.Size())
	}
	raw := h.buffer[:info.Size()]
	if _, err := io.ReadFull(file, raw); err != nil {
		return record, empty, errHistoryStorage
	}
	var extra [1]byte
	if _, err := file.Read(extra[:]); err != io.EOF {
		return record, empty, errHistoryStorage
	}
	digest := sha256.Sum256(raw)
	if entry := h.cache[slot]; entry != nil && entry.digest == digest {
		return entry.record, entry.report, nil
	}
	if json.Unmarshal(raw, &record) != nil ||
		record.Version != 1 || record.SavedAt.IsZero() || record.Source != "archive" && record.Source != "import" ||
		record.ID != historyID(record.Summary) {
		return record, empty, errHistoryStorage
	}
	s, err := bench.DecodeSummary(record.Summary)
	if err != nil {
		return record, empty, errHistoryStorage
	}
	record.Summary = nil
	h.cache[slot] = &historyEntry{digest: digest, record: record, report: s}
	return record, s, nil
}

// One temporary file, opened exclusively while holding the directory lock.
// An interrupted write leaves the old slot intact. Sync before any rotation.
func (h *historyStore) write(slot int, record historyRecord) error {
	const tmp = ".pending"
	if info, err := h.root.Lstat(tmp); err == nil {
		if info.Mode() != 0o600 || h.root.Remove(tmp) != nil {
			return errHistoryStorage
		}
	}
	f, err := h.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errHistoryStorage
	}
	defer h.root.Remove(tmp)
	if err = f.Chmod(0o600); err == nil {
		err = json.NewEncoder(f).Encode(record)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errHistoryStorage
	}
	if h.root.Rename(tmp, historyName(slot)) != nil || h.lock.Sync() != nil {
		return errHistoryStorage
	}
	return nil
}

// retain accepts only summaries previously validated by bench.DecodeSummary
// or bench.ReadSummary. Neither a checkpoint nor a transcript is an input.
func (e *Evaluator) retain(ctx context.Context, s bench.Summary, source string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if source != "archive" && source != "import" {
		return "", errHistoryStorage
	}
	data, err := historyJSON(s)
	if err != nil {
		return "", err
	}
	if _, err := bench.DecodeSummary(data); err != nil {
		return "", errHistoryStorage
	}
	id := historyID(data)
	e.historyMu.Lock()
	defer e.historyMu.Unlock()
	h, err := e.openHistory(true)
	if err != nil {
		return "", errHistoryStorage
	}
	defer h.close()
	free, oldest := -1, -1
	var when time.Time
	for slot := range historyLimit {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		record, _, err := h.read(slot)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if free < 0 {
				free = slot
			}
		case err != nil:
			// Never overwrite an unrecognized or unreadable file.
			continue
		case record.ID == id:
			if record.Source == "archive" || source == "import" {
				return id, nil
			}
			// An independently observed local copy supersedes the import.
			free = slot
		case oldest < 0 || record.SavedAt.Before(when):
			oldest, when = slot, record.SavedAt
		}
	}
	if free < 0 {
		free = oldest
	}
	if free < 0 {
		return "", errHistoryStorage
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	rec := historyRecord{Version: 1, Source: source, SavedAt: time.Now().UTC(), ID: id, Summary: data}
	if err := h.write(free, rec); err != nil {
		return "", err
	}
	return id, nil
}

// history merges immutable slots and the three legacy summaries. Live files
// take precedence for display. Identical saved copies count only once.
func (e *Evaluator) history(ctx context.Context, want string) (historyList, *bench.Summary, error) {
	list := historyList{Items: []historyItem{}, Limit: historyLimit, MaxBytes: historyMaxBytes}
	if e.dir == "" {
		return list, nil, nil
	}
	e.historyMu.Lock()
	defer e.historyMu.Unlock()
	rows := make(map[string]historyItem)
	var selected *bench.Summary
	add := func(id, source string, retained bool, s bench.Summary) {
		if want != "" {
			if id == want {
				selected = &s
			}
			return
		}
		row := historyRow(id, source, retained || rows[id].Retained, s)
		row.SavedAt = rows[id].SavedAt
		rows[id] = row
	}
	h, err := e.openHistory(false)
	if err == nil {
		defer h.close()
		for slot := range historyLimit {
			if err := ctx.Err(); err != nil {
				return list, nil, err
			}
			record, s, err := h.read(slot)
			if err == nil {
				add(record.ID, record.Source, true, s)
				if want == "" {
					row := rows[record.ID]
					row.SavedAt = &record.SavedAt
					rows[record.ID] = row
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				list.Skipped++
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return list, nil, errHistoryStorage
	}
	for _, entry := range []struct{ source, name string }{
		{"previous", "console-previous.json"}, {"pilot", "summary.json"}, {"console", "console/summary.json"},
	} {
		path := filepath.Join(e.dir, entry.name)
		if err := evaluationDirectory(filepath.Dir(path)); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				list.Skipped++
			}
			continue
		}
		s, err := bench.ReadSummary(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				list.Skipped++
			}
			continue
		}
		b, err := historyJSON(s)
		if err != nil {
			list.Skipped++
			continue
		}
		add(historyID(b), entry.source, false, s)
	}
	for _, item := range rows {
		list.Items = append(list.Items, item)
	}
	slices.SortFunc(list.Items, func(a, b historyItem) int {
		if d := b.GeneratedAt.Compare(a.GeneratedAt); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list, selected, nil
}
