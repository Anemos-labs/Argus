package codemap

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	cacheVersion = 9
	// Read older maps until the next verified build, then refresh facts.
	parserRevision = 3
	maxCacheBytes  = 40 << 20
)

var repoName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}/[a-zA-Z0-9_.-]{1,100}$`)

// snapshot stores metadata, never worktree contents or a PR head. Loading
// another commit's snapshot is only a hint for reusing matching blob IDs.
type snapshot struct {
	resolved graph
	Version  int              `json:"version"`
	Scope    string           `json:"scope"`
	Base     string           `json:"base"`
	Files    map[string]*file `json:"files"`
	Skipped  int              `json:"skipped"`
	Recent   *changeWindow    `json:"recent,omitempty"`
	ScanKey  string           `json:"scanKey,omitempty"`
	Changes  *savedChanges    `json:"scanChanges,omitempty"`
	parser   int              // stored in the compact search index
}

type cache struct {
	*os.Root
	key string
}

func inside(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && filepath.IsLocal(rel)
}

// Check the closest existing ancestor before creating storage. A symlink
// in a parent must not cause even an empty directory to appear in the clone.
func checkLocation(checkout, dir string) error {
	for p := dir; ; p = filepath.Dir(p) {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			if inside(checkout, dir) || inside(checkout, resolved) {
				return errors.New("codemap: cache must be outside checkout")
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(p) == p {
			return err
		}
	}
}

func openCache(req Request, checkout string) (*cache, error) {
	owner, name, _ := strings.Cut(req.Repo, "/")
	if req.Installation <= 0 || req.RepositoryID < 0 || !repoName.MatchString(req.Repo) ||
		owner == "." || owner == ".." || name == "." || name == ".." {
		return nil, errors.New("codemap: invalid installation or repository")
	}
	if req.CacheDir == "" {
		return nil, errors.New("codemap: missing cache directory")
	}
	dir, err := filepath.Abs(req.CacheDir)
	if err != nil {
		return nil, err
	}
	// A cache-only lookup supplies no checkout and never creates storage.
	if checkout != "" {
		if err := checkLocation(checkout, dir); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("codemap: expected a service-owned cache directory")
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil || checkout != "" && inside(checkout, dir) {
		return nil, errors.New("codemap: cache must be outside checkout")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("%d/%s", req.Installation, strings.ToLower(req.Repo))
	if req.RepositoryID > 0 {
		id = fmt.Sprintf("%d/id:%d", req.Installation, req.RepositoryID)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
	return &cache{Root: root, key: key}, nil
}

func (c *cache) filename() string { return c.key + ".map" }

type cacheRead uint8

const (
	loadSnapshot cacheRead = iota // reusable symbols and resolved graph
	loadGraph                     // resolved paths and links for search
	checkIndex                    // validate all paths and links without expanding links
)

// load treats missing, incompatible and damaged files as cold starts. The
// checksum detects torn writes or corruption. The directory must be private.
func (c *cache) load(mode cacheRead) (*snapshot, error) {
	fi, err := c.Lstat(c.filename())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("codemap: unexpected cache file type")
	}
	f, err := c.Open(c.filename())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err = f.Stat() // read the size of this exact atomically published file
	if err != nil {
		return nil, err
	}
	index, metadata, err := readCacheData(f, fi.Size(), mode)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, nil
	}
	if err != nil || index == nil {
		return nil, err
	}
	view := c.decodeIndex(index, mode)
	if view == nil || mode != loadSnapshot {
		return view, nil
	}
	var s snapshot
	if json.Unmarshal(metadata, &s) != nil || s.Version != cacheVersion || s.Scope != c.key ||
		s.Base != view.Base || s.Files == nil || len(s.Files) != len(view.resolved.paths) || s.Skipped < 0 {
		return nil, nil
	}
	for _, name := range view.resolved.paths {
		f := s.Files[name]
		if f == nil || !isOID(f.OID) || f.Size < 0 || f.Size > maxFileBytes {
			return nil, nil
		}
	}
	s.resolved = view.resolved
	s.parser = view.parser
	if !s.Recent.valid(len(view.resolved.paths)) {
		s.Recent = nil
	}
	return &s, nil
}

// The digest covers the length prefix, index and symbol metadata together.
// For cache-only reads, stream the metadata through the digest without
// retaining it. Bounds apply before any allocation from the length prefix.
func readCacheData(r io.Reader, size int64, mode cacheRead) ([]byte, []byte, error) {
	var header [sha256.Size + 4]byte
	if size > maxCacheBytes || size <= int64(len(header)) {
		return nil, nil, nil
	}
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, nil, err
	}
	length := header[sha256.Size:]
	n := int64(binary.BigEndian.Uint32(length))
	body := size - int64(len(header))
	if n == 0 || n >= body {
		return nil, nil, nil
	}
	keep := n
	if mode == loadSnapshot {
		keep = body
	}
	data := make([]byte, keep)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, nil, err
	}
	h := sha256.New()
	h.Write(length)
	h.Write(data)
	if keep < body {
		if _, err := io.CopyN(h, r, body-keep); err != nil {
			return nil, nil, err
		}
	}
	if !bytes.Equal(header[:sha256.Size], h.Sum(nil)) {
		return nil, nil, nil
	}
	return data[:n], data[n:], nil
}

// Concurrent requests can safely finish in either order. Readers always match
// the exact base or reconcile every entry against the requested tree again.
func (c *cache) write(s *snapshot) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	index, err := s.encodeIndex()
	if err != nil {
		return err
	}
	if len(data)+len(index)+sha256.Size+4 > maxCacheBytes {
		if s.ScanKey != "" || s.Changes != nil {
			// Never displace the graph or co-edit counts for a comparison.
			without := *s
			without.ScanKey, without.Changes = "", nil
			return c.write(&without)
		}
		if s.Recent != nil {
			// Optional counts must never displace existing dependency data.
			without := *s
			without.Recent = nil
			return c.write(&without)
		}
		return errors.New("codemap: metadata exceeds cache limit")
	}
	var salt [12]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	tmp := ".map-" + hex.EncodeToString(salt[:])
	f, err := c.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer c.Remove(tmp)
	digest := sha256.New()
	digest.Write(index)
	digest.Write(data)
	_, err = f.Write(digest.Sum(nil))
	if err == nil {
		_, err = f.Write(index)
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return c.Rename(tmp, c.filename())
}
