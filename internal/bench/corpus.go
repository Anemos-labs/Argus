// Package bench evaluates fixed reviewer configurations on isolated, synthetic
// pull requests. Only the two snapshots of a case are shown to the model.
package bench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxCases    = 256
	maxFile     = 128 << 10
	maxSnapshot = 1 << 20
	maxCorpus   = 32 << 20
	maxFindings = 128
)

var (
	labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	fileRE  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,119}$`)
)

type expectation struct {
	Path        string `json:"path"`
	Start       int    `json:"start"`
	End         int    `json:"end"`
	Category    string `json:"category"`
	Pattern     string `json:"pattern"`
	Description string `json:"description"`
	re          *regexp.Regexp
}

type fixture struct {
	ID         string        `json:"id"`
	Suite      string        `json:"suite"`
	Split      string        `json:"split"`
	Language   string        `json:"language"`
	Title      string        `json:"title"`
	Pair       string        `json:"pair"`
	Expected   []expectation `json:"expected"`
	base, head snapshot
	digest     string
}

type snapshot map[string][]byte

func digest(v any) string {
	// Inputs are bounded JSON-compatible structs, snapshots and strings.
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

// readRegular refuses special files before opening them. The enclosing os.Root
// also prevents path components in a generated report from escaping the trial.
func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected a bounded regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("file changed during open")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("unreadable or oversized file")
	}
	return b, nil
}

func readSnapshot(root *os.Root, dir string) (snapshot, int, error) {
	if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
		return nil, 0, errors.New("expected a real snapshot directory")
	}
	files := snapshot{}
	size := 0
	err := fs.WalkDir(root.FS(), dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == dir {
			if !d.IsDir() {
				return errors.New("expected a snapshot directory")
			}
			return nil
		}
		component := d.Name()
		if !fileRE.MatchString(component) || strings.EqualFold(component, "AGENTS.md") || strings.EqualFold(component, "CLAUDE.md") {
			return errors.New("disallowed snapshot path")
		}
		rel := strings.TrimPrefix(name, dir+"/")
		if len(rel) > 256 {
			return errors.New("snapshot path is too long")
		}
		if d.IsDir() {
			return nil
		}
		b, err := readRegular(root, name, maxFile)
		if err != nil {
			return err
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return errors.New("snapshots must contain UTF-8 text only")
		}
		size += len(b)
		if size > maxSnapshot || len(files) >= 128 {
			return errors.New("snapshot limit exceeded")
		}
		files[rel] = b
		return nil
	})
	if err == nil && len(files) == 0 {
		return nil, 0, errors.New("empty snapshot")
	}
	return files, size, err
}

// These labels are also displayed by the console on imported reports.
var (
	splits    = [...]string{"dev", "holdout"}
	suites    = [...]string{"policy", "correctness", "context", "access", "consent", "retention"}
	languages = [...]string{"go", "python", "javascript"}
)

const maxStrata = len(splits) * len(suites) * len(languages)

func validStratum(split, suite, language string) bool {
	return slices.Contains(splits[:], split) && slices.Contains(suites[:], suite) && slices.Contains(languages[:], language)
}

func loadCase(root *os.Root, id string) (fixture, int, error) {
	var c fixture
	b, err := readRegular(root, path.Join(id, "case.json"), 64<<10)
	if err != nil {
		return c, 0, err
	}
	if err := decode(b, &c); err != nil {
		return c, 0, errors.New("invalid case.json")
	}
	if c.ID != id || !labelRE.MatchString(c.Pair) || !validStratum(c.Split, c.Suite, c.Language) ||
		strings.TrimSpace(c.Title) == "" || c.Expected == nil || len(c.Expected) > 16 {
		return c, 0, errors.New("invalid case metadata")
	}
	var n, m int
	c.base, n, err = readSnapshot(root, path.Join(id, "base"))
	if err != nil {
		return c, 0, fmt.Errorf("base: %w", err)
	}
	c.head, m, err = readSnapshot(root, path.Join(id, "head"))
	if err != nil {
		return c, 0, fmt.Errorf("head: %w", err)
	}
	if digest(c.base) == digest(c.head) {
		return c, 0, errors.New("empty diff")
	}
	for i := range c.Expected {
		e := &c.Expected[i]
		content, ok := c.head[e.Path]
		lines := bytes.Count(content, []byte("\n"))
		if len(content) > 0 && content[len(content)-1] != '\n' {
			lines++
		}
		if !ok || bytes.Equal(c.base[e.Path], content) || e.Start < 1 || e.End < e.Start || e.End > lines ||
			!labelRE.MatchString(e.Category) || strings.TrimSpace(e.Description) == "" || len(e.Pattern) > 2048 {
			return c, 0, fmt.Errorf("invalid expectation %d", i+1)
		}
		e.re, err = regexp.Compile(e.Pattern)
		if err != nil || e.re.MatchString("") {
			return c, 0, fmt.Errorf("expectation %d needs a nonempty RE2 pattern", i+1)
		}
	}
	c.digest = digest([]any{c, c.base, c.head})
	return c, len(b) + m + n, nil
}

// loadCorpus validates pairs before filtering, keeping control twins and their
// positive counterpart in the same split. A proof or a label is never copied.
func loadCorpus(dir string) ([]fixture, error) {
	root, err := os.OpenRoot(filepath.Clean(dir))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	pairs := map[string][]fixture{}
	var order []string
	count, used := 0, 0
	for _, entry := range entries {
		id := entry.Name()
		if strings.HasPrefix(id, ".") || entry.Type().IsRegular() {
			continue
		}
		if !entry.IsDir() || !labelRE.MatchString(id) {
			return nil, errors.New("unexpected entry in corpus")
		}
		c, n, err := loadCase(root, id)
		if err != nil {
			return nil, fmt.Errorf("case %s: %w", id, err)
		}
		count++
		used += n
		if count > maxCases || used > maxCorpus {
			return nil, errors.New("corpus limit exceeded")
		}
		if _, exists := pairs[c.Pair]; !exists {
			order = append(order, c.Pair)
		}
		pairs[c.Pair] = append(pairs[c.Pair], c)
	}
	if count == 0 {
		return nil, errors.New("no cases in corpus")
	}
	var all []fixture
	for _, key := range order {
		p := pairs[key]
		if len(p) != 2 || p[0].Split != p[1].Split || p[0].Suite != p[1].Suite ||
			p[0].Language != p[1].Language || p[0].Title != p[1].Title || (len(p[0].Expected) == 0) == (len(p[1].Expected) == 0) ||
			digest(p[0].base) != digest(p[1].base) || digest(p[0].head) == digest(p[1].head) {
			return nil, fmt.Errorf("pair %s must be a matched positive and clean control", key)
		}
		all = append(all, p...)
	}
	return all, nil
}
