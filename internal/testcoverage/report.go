// Package testcoverage matches explicitly supplied test measurements to
// an immutable selection of files. It never reads the paths inside a report.
package testcoverage

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"unicode/utf8"
)

const (
	MaxReports     = 12
	maxBytes       = 32 << 20
	maxTotalBytes  = 64 << 20
	maxRecords     = 500_000
	maxRegions     = 20_000
	maxFileRegions = 256
)

var (
	errFile         = errors.New("choose a readable, regular coverage file up to 32 MiB, with at most 64 MiB across reports")
	errFormat       = errors.New("could not read this coverage report. Use LCOV, Cobertura XML, coverage.py JSON or a Go cover profile")
	errLimit        = errors.New("coverage input is too large. Use at most 12 reports and 500,000 measurements")
	errConflict     = errors.New("the reports disagree about the source revision. Rerun the tests on the same checkout")
	errTest         = errors.New("use --test-coverage with one tracked test path and its own report, such as tests/cart.test.js=cart.info")
	errTestContexts = errors.New("this report already contains test contexts. Use --coverage without a test path")
	errTestConflict = errors.New("the same report was assigned to different runs. Use a separate report for each test file")
	errContext      = errors.New("too many test associations. Use a smaller report or export totals without test contexts")
)

// Test is optional. It identifies a test run in isolation, never an
// instruction to read or execute the path. Only File is opened.
type Input struct {
	File, Test string
}

// Changes are sorted, disjoint, one-based inclusive ranges. Selected with
// no ranges means the entire file. Other files disambiguate report paths.
type Source struct {
	Path, GoPath string
	Lines        int
	Selected     bool
	Test         bool
	Changes      [][2]int
}

type Counts struct {
	Hit    int `json:"hit"`
	Missed int `json:"missed"`
}

func (c *Counts) add(hit bool) {
	if hit {
		c.Hit++
	} else {
		c.Missed++
	}
}

// Region represents adjacent lines with the same result or one Go block.
// Go block end columns are exclusive. Blocks are never counted as lines.
type Region struct {
	Start       int  `json:"start"`
	End         int  `json:"end"`
	StartColumn int  `json:"startColumn,omitempty"`
	EndColumn   int  `json:"endColumn,omitempty"`
	Hit         bool `json:"hit"`
}

type File struct {
	Path      string    `json:"path"`
	State     string    `json:"state"`
	Edited    int       `json:"edited,omitempty"`
	Lines     Counts    `json:"lines"`
	Blocks    Counts    `json:"blocks"`
	Regions   []Region  `json:"regions,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	Tests     []TestHit `json:"tests,omitempty"`
}

type Report struct {
	Reports     int      `json:"reports"`
	Formats     []string `json:"formats"`
	Files       []File   `json:"files"`
	Lines       Counts   `json:"lines"`
	Blocks      Counts   `json:"blocks"`
	Unmatched   int      `json:"unmatched"`
	Ambiguous   int      `json:"ambiguous"`
	NoData      int      `json:"noData"`
	OutOfRange  int      `json:"outOfRange"`
	TestPaths   []string `json:"testPaths,omitempty"`
	TestReports int      `json:"testReports,omitempty"`
}

type position struct{ start, end, startColumn, endColumn int }
type measurement struct {
	hit        bool
	checksum   string
	statements int
}

type target struct {
	Source
	listed, stale bool
	results       map[position]measurement
	hits          map[execution]struct{}
}

type reader struct {
	ctx                    context.Context
	root                   string
	files                  map[string]*target
	modules                map[string]*target
	basenames              map[string]int
	out                    Report
	records                int
	test                   *target
	testIndex              map[*target]int
	contexts, associations int
}

// Read combines runs of the same revision by measurement identity. A
// positive count in either run wins. Raw counts and source names from the
// reports are deliberately absent from output and errors.
func Read(ctx context.Context, root string, sources []Source, inputs []Input) (*Report, error) {
	if len(inputs) == 0 || len(inputs) > MaxReports {
		return nil, errLimit
	}
	r := reader{ctx: ctx, root: root, files: make(map[string]*target), modules: make(map[string]*target)}
	r.out.Reports = len(inputs)
	r.basenames = make(map[string]int)
	for _, src := range sources {
		r.basenames[path.Base(src.Path)]++
		t := &target{Source: src}
		r.files[src.Path] = t
		if src.GoPath != "" {
			if _, exists := r.modules[src.GoPath]; exists {
				r.modules[src.GoPath] = nil
			} else {
				r.modules[src.GoPath] = t
			}
		}
	}
	left := maxTotalBytes
	seen := make(map[string]*target)
	for _, input := range inputs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.test = nil
		if input.Test != "" {
			r.out.TestReports++
			r.test = r.testFile(input.Test)
			if r.test == nil {
				return nil, errTest
			}
		}
		if other, exists := seen[input.File]; exists && other != r.test {
			return nil, errTestConflict
		}
		seen[input.File] = r.test
		data, err := readFile(input.File, min(maxBytes, left))
		if err != nil {
			return nil, err
		}
		left -= len(data)
		data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
		var format string
		switch {
		case bytes.HasPrefix(data, []byte("<")):
			format, err = "Cobertura", r.cobertura(data)
		case bytes.HasPrefix(data, []byte("mode:")):
			format, err = "Go", r.goProfile(data)
		case bytes.HasPrefix(data, []byte("{")):
			format, err = "coverage.py", r.python(data)
		default:
			format, err = "LCOV", r.lcov(data)
		}
		if err != nil {
			return nil, err
		}
		if !slices.Contains(r.out.Formats, format) {
			r.out.Formats = append(r.out.Formats, format)
		}
	}
	slices.Sort(r.out.Formats)
	r.out.Files = []File{}
	var selected []*target
	for _, t := range r.files {
		if t.Selected {
			selected = append(selected, t)
		}
	}
	r.indexTests(selected)
	// Share the detail limit across every file. Consume short reports first
	// so even the last file in a large scan can show its missed locations.
	slices.SortFunc(selected, func(a, b *target) int {
		return cmp.Or(cmp.Compare(len(a.results), len(b.results)), cmp.Compare(a.Path, b.Path))
	})
	remaining := maxRegions
	for i, t := range selected {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f := r.summarize(t, min(maxFileRegions, remaining/(len(selected)-i)))
		remaining -= len(f.Regions)
		r.out.Files = append(r.out.Files, f)
	}
	slices.SortFunc(r.out.Files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	return &r.out, nil
}

func readFile(name string, limit int) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > int64(limit) {
		return nil, errFile
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, errFile
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errFile
	}
	// Size is already bounded. Read one extra byte to detect growth without
	// repeatedly reallocating the entire report as it is read.
	data := make([]byte, info.Size()+1)
	n, err := io.ReadFull(f, data)
	if int64(n) != info.Size() || (err != io.ErrUnexpectedEOF && err != io.EOF) {
		return nil, errFile
	}
	data = data[:n]
	if len(data) == 0 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errFormat
	}
	return data, nil
}

func (r *reader) measure(t *target, p position, value measurement) error {
	r.records++
	if r.records > maxRecords {
		return errLimit
	}
	if t == nil || !t.Selected || t.stale {
		return nil
	}
	end := p.end
	if p.endColumn == 1 && end > p.start {
		end--
	}
	if end > t.Lines {
		// Never mix a known range mismatch with apparently valid hits.
		t.stale = true
		t.results = nil
		t.hits = nil
		return nil
	}
	if len(t.Changes) > 0 {
		// Find the first edit ending on or after the start of this record.
		i, _ := slices.BinarySearchFunc(t.Changes, p.start, func(span [2]int, line int) int { return cmp.Compare(span[1], line) })
		if i == len(t.Changes) || t.Changes[i][0] > end {
			return nil
		}
	}
	if t.results == nil {
		t.results = map[position]measurement{}
	}
	hit := value.hit
	if old, found := t.results[p]; found {
		if old.statements != value.statements || old.checksum != "" && value.checksum != "" && old.checksum != value.checksum {
			return errConflict
		}
		if value.checksum == "" {
			value.checksum = old.checksum
		}
		value.hit = value.hit || old.hit
	}
	t.results[p] = value
	// A different report's positive counter cannot earn this test credit.
	if hit && r.test != nil {
		return r.attribute(t, r.test, p)
	}
	return nil
}

func (r *reader) summarize(t *target, limit int) File {
	f := File{Path: t.Path, Tests: r.testHits(t)}
	for _, edit := range t.Changes {
		f.Edited += edit[1] - edit[0] + 1
	}
	switch {
	case t.stale:
		f.State = "out_of_range"
		r.out.OutOfRange++
	case !t.listed:
		f.State = "missing"
		r.out.NoData++
	case len(t.results) == 0:
		f.State = "no_overlap"
		r.out.NoData++
	default:
		f.State = "measured"
	}
	positions := slices.Collect(maps.Keys(t.results))
	slices.SortFunc(positions, func(a, b position) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.startColumn, b.startColumn),
			cmp.Compare(a.end, b.end), cmp.Compare(a.endColumn, b.endColumn))
	})
	// Preserve missed locations first when a large file needs sampling.
	for _, hit := range []bool{false, true} {
		for _, p := range positions {
			if t.results[p].hit != hit {
				continue
			}
			if p.startColumn > 0 {
				f.Blocks.add(hit)
				r.out.Blocks.add(hit)
			} else {
				f.Lines.add(hit)
				r.out.Lines.add(hit)
				if n := len(f.Regions); n > 0 {
					last := &f.Regions[n-1]
					if last.Hit == hit && last.StartColumn == 0 && last.End+1 == p.start {
						last.End = p.end
						continue
					}
				}
			}
			if len(f.Regions) == limit {
				f.Truncated = true
				continue
			}
			f.Regions = append(f.Regions, Region{p.start, p.end, p.startColumn, p.endColumn, hit})
		}
	}
	return f
}
