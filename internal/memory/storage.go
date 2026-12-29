package memory

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Store is safe for concurrent use. Use a dedicated service-owned directory
// outside any checkout or directory mounted into a reviewer sandbox.
type Store struct {
	dir  string
	info os.FileInfo
	now  func() time.Time
}

// Open creates the directory if necessary. Files and directory locks are
// opened per transaction, so a Store holds no resources that need closing.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, ErrStorage
	}
	dir, err := filepath.Abs(dir)
	if err != nil || os.MkdirAll(dir, 0o700) != nil {
		return nil, ErrStorage
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o022 != 0 {
		return nil, ErrStorage
	}
	return &Store{dir: dir, info: fi, now: time.Now}, nil
}

type shard struct {
	root  *os.Root
	dir   *os.File
	scope Scope
	now   time.Time
}

// access serializes short disk transactions. There is no in-memory cache of
// claims, so another worker's revoke is visible on the next read.
func (s *Store) access(sc Scope, fn func(*shard) error) error {
	sc, err := sc.canonical()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return ErrStorage
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return ErrStorage
	}
	defer dir.Close()
	fi, err := dir.Stat()
	if err != nil || !os.SameFile(s.info, fi) || fi.Mode().Perm()&0o022 != 0 {
		return ErrStorage
	}
	unlock, err := lockDirectory(dir)
	if err != nil {
		return ErrStorage
	}
	defer unlock()
	return fn(&shard{root: root, dir: dir, scope: sc, now: s.now().UTC()})
}

type document struct {
	Version      int     `json:"version"`
	Installation int64   `json:"installation"`
	Target       string  `json:"target"`
	Entries      []Entry `json:"entries"`

	// Keep internal counters out of the dashboard entries. Original v1 files
	// have no counters and need no rewrite until an operator renews a note.
	Renewals map[string]uint64 `json:"renewals,omitempty"`
}

// No user-controlled path component reaches the filesystem. Verify the
// embedded scope again when reading to catch misdirected restores or copies.
func (sh *shard) location(org bool) (string, document) {
	target := sh.scope.Repo
	owner, _, _ := strings.Cut(target, "/")
	if org {
		target = owner
	} else if sh.scope.RepositoryID > 0 {
		// The delimiter cannot occur in a valid owner or repository name.
		// A same-owner rename retains the history. A recreated repo does not.
		target = fmt.Sprintf("%s#%d", owner, sh.scope.RepositoryID)
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%d/%s", sh.scope.Installation, target)))
	return fmt.Sprintf("%x.json", key), document{
		Version: 1, Installation: sh.scope.Installation, Target: target,
	}
}

func (sh *shard) read(org bool) ([]Entry, error) {
	name, want := sh.location(org)
	fi, err := sh.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	// MaxEntries, MaxTextBytes and MaxPaths bound the writer. Bound the
	// decoder as well in case of a damaged file or bad restore.
	const maxBytes = 4 << 20
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 || fi.Size() > maxBytes {
		return nil, ErrStorage
	}
	f, err := sh.root.Open(name)
	if err != nil {
		return nil, ErrStorage
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, maxBytes+1))
	dec.DisallowUnknownFields()
	var doc document
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF ||
		doc.Version != want.Version || doc.Installation != want.Installation ||
		doc.Target != want.Target || doc.Entries == nil || len(doc.Entries) > MaxEntries {
		return nil, ErrStorage
	}
	keys := make(map[string]bool, len(doc.Entries))
	for i := range doc.Entries {
		e := &doc.Entries[i]
		if keys[e.ID] || !e.valid(org) {
			return nil, ErrStorage
		}
		keys[e.ID] = true
		if n := doc.Renewals[e.ID]; n != 0 {
			e.renewals = n
			delete(doc.Renewals, e.ID)
		}
		e.expire(sh.now)
	}
	if len(doc.Renewals) != 0 {
		return nil, ErrStorage // zero counter or reference to a missing entry
	}
	return doc.Entries, nil
}

func (e Entry) valid(org bool) bool {
	in, err := e.Input.canonical()
	if err != nil || in.Text != e.Text || in.TTLDays != e.TTLDays || !slices.Equal(in.Paths, e.Paths) ||
		e.Org != org || !idPattern.MatchString(e.ID) || (e.ID[0] == 'o') != org ||
		e.CreatedAt.IsZero() || e.ConfirmedAt.IsZero() ||
		!e.ExpiresAt.Equal(e.ConfirmedAt.Add(time.Duration(e.TTLDays)*24*time.Hour)) {
		return false
	}
	if org {
		return (e.Status == Active || e.Status == Expired) && e.VerifiedAt.Equal(e.ConfirmedAt) &&
			e.BaseSHA == "" && e.CheckedSHA == "" && len(e.Evidence) == 0 && len(e.ChangedPaths) == 0
	}
	if e.CheckedSHA != "" && !shaPattern.MatchString(e.CheckedSHA) {
		return false
	}
	for i, path := range e.ChangedPaths {
		if e.CheckedSHA == "" || !slices.Contains(e.Paths, path) || (i > 0 && e.ChangedPaths[i-1] >= path) {
			return false
		}
	}
	switch e.Status {
	case Pending:
		return e.VerifiedAt.IsZero() && e.BaseSHA == "" && e.CheckedSHA == "" && len(e.Evidence) == 0
	case Active:
		if e.CheckedSHA != "" || e.BaseSHA == "" {
			return false
		}
	case Stale:
		if e.CheckedSHA == "" {
			return false
		}
	case Expired:
	default:
		return false
	}
	if e.BaseSHA == "" {
		return e.VerifiedAt.IsZero() && len(e.Evidence) == 0
	}
	if !shaPattern.MatchString(e.BaseSHA) || e.VerifiedAt.IsZero() || len(e.Evidence) != len(e.Paths) {
		return false
	}
	for i, file := range e.Evidence {
		if file.Path != e.Paths[i] || !file.valid(len(e.BaseSHA)) {
			return false
		}
	}
	return true
}

func (sh *shard) write(org bool, entries []Entry) error {
	name, doc := sh.location(org)
	doc.Entries = entries
	for i := range entries {
		if n := entries[i].renewals; n != 0 {
			if doc.Renewals == nil {
				doc.Renewals = make(map[string]uint64)
			}
			doc.Renewals[entries[i].ID] = n
		}
	}
	tmp := ".pending-" + rand.Text()
	f, err := sh.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return ErrStorage
	}
	defer sh.root.Remove(tmp)
	if json.NewEncoder(f).Encode(doc) != nil || f.Sync() != nil {
		f.Close()
		return ErrStorage
	}
	if f.Close() != nil || sh.root.Rename(tmp, name) != nil || sh.dir.Sync() != nil {
		return ErrStorage
	}
	return nil
}
