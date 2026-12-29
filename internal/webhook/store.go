package webhook

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// ReplayStore shares a receipt window across handlers in one process. Open a
// single store per file and pass the same pointer to every Handler. A nil
// Handler.Replay keeps the default, process-local in-memory behavior.
type ReplayStore struct {
	cache replayCache
}

type replayFile struct {
	path   string
	window time.Duration
}

const maxReceiptFile = 1 << 20

// Errors deliberately exclude request data, signatures and local file names.
var (
	ErrReplayConfig  = errors.New("webhook receipts require a private file and a positive window")
	ErrReplayCorrupt = errors.New("malformed or oversized webhook receipt file")
	ErrReplayStorage = errors.New("webhook receipt storage unavailable")
)

type diskReceipt struct {
	Digest  string    `json:"digest"`
	Expires time.Time `json:"expires"`
}

// OpenReplayStore loads existing receipts, discards expired ones, and verifies
// that the private state file can be replaced atomically. A shorter window also
// caps the remaining life of imported receipts. The store holds no open files
// between requests. Concurrent writers in separate processes are unsupported.
func OpenReplayStore(path string, window time.Duration) (*ReplayStore, error) {
	if window <= 0 || path == "" || filepath.Base(path) == "." || filepath.Base(path) == ".." {
		return nil, ErrReplayConfig
	}
	path, err := filepath.Abs(path)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return nil, ErrReplayStorage
	}
	f := &replayFile{path, window}
	s := &ReplayStore{cache: replayCache{
		pending: make(map[digest]*admission), accepted: make(map[digest]struct{}), file: f,
	}}
	info, err := f.check()
	if err != nil {
		return nil, err
	}
	if info != nil {
		if err := f.load(&s.cache, info, time.Now()); err != nil {
			return nil, err
		}
	}
	if err := f.save(s.cache.order, nil); err != nil {
		return nil, err
	}
	return s, nil
}

func (f *replayFile) check() (os.FileInfo, error) {
	dir, err := os.Lstat(filepath.Dir(f.path))
	if err != nil {
		return nil, ErrReplayStorage
	}
	if !dir.IsDir() || dir.Mode().Perm()&0o022 != 0 {
		return nil, ErrReplayConfig
	}
	info, err := os.Lstat(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrReplayStorage
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, ErrReplayConfig
	}
	if info.Size() > maxReceiptFile {
		return nil, ErrReplayCorrupt
	}
	return info, nil
}

func (f *replayFile) load(c *replayCache, expected os.FileInfo, now time.Time) error {
	in, err := os.Open(f.path)
	if err != nil {
		return ErrReplayStorage
	}
	defer in.Close()
	if actual, err := in.Stat(); err != nil || !os.SameFile(expected, actual) {
		return ErrReplayStorage
	}
	d := json.NewDecoder(io.LimitReader(in, maxReceiptFile+1))
	d.DisallowUnknownFields()
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return ErrReplayCorrupt
	}
	seen := make(map[digest]struct{})
	for d.More() {
		var row diskReceipt
		var k digest
		if len(seen) >= replayLimit || d.Decode(&row) != nil || row.Expires.IsZero() ||
			len(row.Digest) != hex.EncodedLen(len(k)) {
			return ErrReplayCorrupt
		}
		if _, err := hex.Decode(k[:], []byte(row.Digest)); err != nil {
			return ErrReplayCorrupt
		}
		if _, duplicate := seen[k]; duplicate {
			return ErrReplayCorrupt
		}
		seen[k] = struct{}{}
		if !row.Expires.After(now) {
			continue
		}
		if max := now.Add(f.window); row.Expires.After(max) {
			row.Expires = max
		}
		c.remember(k, row.Expires)
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim(']') || d.Decode(new(any)) != io.EOF {
		return ErrReplayCorrupt
	}
	return nil
}

func (f *replayFile) prepare() (*os.File, error) {
	if _, err := f.check(); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".webhook-receipts-*.tmp")
	if err != nil {
		return nil, ErrReplayStorage
	}
	return tmp, nil
}

func discard(tmp *os.File) {
	_ = tmp.Close()
	_ = os.Remove(tmp.Name())
}

// save runs under the cache lock. Use a same-directory rename so a restart
// observes either the last committed window or the complete replacement.
func (f *replayFile) save(receipts []receipt, tmp *os.File) error {
	if tmp == nil {
		var err error
		if tmp, err = f.prepare(); err != nil {
			return err
		}
	}
	renamed := false
	defer func() {
		if !renamed {
			discard(tmp)
		}
	}()
	if writeReceipts(tmp, receipts) != nil || tmp.Sync() != nil || tmp.Close() != nil {
		return ErrReplayStorage
	}
	if _, err := f.check(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return ErrReplayStorage
	}
	renamed = true
	dir, err := os.Open(filepath.Dir(f.path))
	if err != nil {
		return ErrReplayStorage
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return ErrReplayStorage
	}
	return nil
}

// Stream the two fixed-format fields so committing a full window does not
// allocate thousands of temporary strings or a complete JSON buffer. Both hex
// and UTC RFC 3339 timestamps are safe to include without additional escaping.
func writeReceipts(out io.Writer, receipts []receipt) error {
	if len(receipts) > replayLimit {
		return ErrReplayCorrupt
	}
	w := bufio.NewWriterSize(out, min(32<<10, len(receipts)*128+3))
	_ = w.WriteByte('[')
	var buf [128]byte
	for i, r := range receipts {
		row := buf[:0]
		if i != 0 {
			row = append(row, ',')
		}
		row = append(row, `{"digest":"`...)
		row = hex.AppendEncode(row, r.key[:])
		row = append(row, `","expires":"`...)
		row, err := r.expires.UTC().AppendText(row)
		if err != nil {
			return err
		}
		row = append(row, '"', '}')
		if _, err := w.Write(row); err != nil {
			return err
		}
	}
	_, _ = w.WriteString("]\n")
	return w.Flush()
}
