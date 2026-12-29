// Package changes binds review evidence to immutable Git objects. It never
// reads source files from the working tree or executes code in the proposal.
package changes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// File uses inclusive, one-based line ranges on the head side. A deletion
// anchors to the next surviving line, or the last line at end of file.
type File struct {
	Path  string
	Lines [][2]int
	// Gitlink identifies a submodule pointer on either side of the change.
	// Only the pointer is present in this tree. Its contents need human review.
	Gitlink bool
	// Evidence requires actual added or modified text. Moving an identical
	// file, changing permissions or removing lines does not qualify.
	Evidence bool
}

// Partial flags incomplete source coverage. Truncated flags omitted paths,
// shortened excerpts and line-ending changes hidden by the prompt format.
// A context-only reader needs both flags to be false.
type Diff struct {
	Files          []File
	Partial        bool
	Truncated      bool
	Context        string
	quotes         map[string]map[int]string
	omittedGitlink bool
}

// Gitlinks returns the changed submodule paths. One empty entry means that
// additional paths were omitted for safety or size. Partial is then true.
func (d Diff) Gitlinks() []string {
	var names []string
	for _, f := range d.Files {
		if f.Gitlink {
			names = append(names, f.Path)
		}
	}
	if d.omittedGitlink {
		names = append(names, "")
	}
	return names
}

// Quote returns the exact anchored head line without its line terminator.
// Public slices and any clipped prompt text cannot grant further anchors.
func (d Diff) Quote(path string, line int) (string, bool) {
	s, ok := d.quotes[path][line]
	return s, ok
}

const (
	maxLines  = 400_000
	maxPrompt = 24_000
)

// Read compares two full commit IDs. Supply the PR fork point as base.
func Read(ctx context.Context, dir, base, head string) (Diff, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	base, head = strings.ToLower(base), strings.ToLower(head)
	g, err := openGit(ctx, dir, base, head)
	if err != nil {
		return Diff{}, err
	}
	edits, skipped, err := g.list(base, head)
	if err != nil {
		return Diff{}, err
	}
	blobs, err := g.blobs(edits)
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Partial: skipped.partial, omittedGitlink: skipped.gitlink, quotes: make(map[string]map[int]string)}
	// The path list may itself be abbreviated, with no header or marker
	// available for the omitted entries.
	p := prompt{truncated: skipped.partial}
	linesLeft, bytesLeft := maxLines, maxTotal
	for _, c := range edits {
		if err := ctx.Err(); err != nil {
			return Diff{}, err
		}
		d.Files = append(d.Files, File{Path: c.path, Gitlink: c.gitlink()})
		f := &d.Files[len(d.Files)-1]
		p.header(c)
		if f.Gitlink {
			p.gitlink(c)
			c = c.source()
		}
		if !c.regular() {
			d.Partial = true
			p.add("[unsupported file type]\n")
			continue
		}
		if c.old == c.new {
			continue
		}
		a, aok := blobs[c.old]
		b, bok := blobs[c.new]
		// Account per path as well as per Git object. A large blob may be
		// copied into hundreds of paths without increasing the batch size.
		if !aok || !bok || len(a)+len(b) > bytesLeft {
			d.Partial = true
			p.add("[source exceeds byte limit]\n")
			continue
		}
		bytesLeft -= len(a) + len(b)
		needed := lineCount(a) + lineCount(b)
		if !text(a) || !text(b) || needed > linesLeft {
			d.Partial = true
			p.add("[binary, invalid text or over limit]\n")
			continue
		}
		linesLeft -= needed
		oldLines, newLines := split(a), split(b)
		hunks, err := g.hunks(c, oldLines, newLines)
		if errors.Is(err, errLarge) {
			d.Partial = true
			p.add("[diff over limit]\n")
			continue
		}
		if err != nil {
			return Diff{}, err
		}
		quotes := make(map[int]string)
		for _, h := range hunks {
			start, end := h.new+1, h.new+h.added
			if h.added > 0 {
				f.Evidence = !c.moved
			} else if len(newLines) > 0 {
				start = min(start, len(newLines))
				end = start
			}
			if start <= end {
				f.anchor(start, end)
				for n := start; n <= end; n++ {
					line := newLines[n-1]
					if n < len(newLines) || b[len(b)-1] == '\n' {
						line = strings.TrimSuffix(line, "\r")
					}
					quotes[n] = line
				}
			}
		}
		d.quotes[c.path] = quotes
		if !p.truncated && hiddenEndings(a, b, oldLines, newLines, hunks) {
			p.truncated = true
		}
		p.render(oldLines, newLines, hunks)
	}
	if ctx.Err() != nil {
		return Diff{}, ctx.Err()
	}
	d.Context = p.finish()
	d.Truncated = p.truncated
	return d, nil
}

func text(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

func lineCount(b []byte) int {
	n := bytes.Count(b, []byte{'\n'})
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}

func split(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// The renderer normalizes CRLF and omits Git's missing-newline markers.
// Detect changes it cannot show, without rejecting ordinary edits in files
// that consistently use CRLF or consistently omit their final newline.
func hiddenEndings(a, b []byte, old, new []string, hunks []hunk) bool {
	oldLF := len(a) > 0 && a[len(a)-1] == '\n'
	newLF := len(b) > 0 && b[len(b)-1] == '\n'
	if len(a) > 0 && len(b) > 0 && oldLF != newLF {
		return true
	}
	for _, h := range hunks {
		x, y := old[h.old:h.old+h.removed], new[h.new:h.new+h.added]
		// A bare final CR is source text that line() silently removes.
		// Other unterminated lines have no LF/CRLF style to compare.
		if !oldLF && len(x) > 0 && h.old+len(x) == len(old) {
			if strings.HasSuffix(x[len(x)-1], "\r") {
				return true
			}
			x = x[:len(x)-1]
		}
		if !newLF && len(y) > 0 && h.new+len(y) == len(new) {
			if strings.HasSuffix(y[len(y)-1], "\r") {
				return true
			}
			y = y[:len(y)-1]
		}
		if len(x) == 0 || len(y) == 0 {
			continue
		}
		crlf := func(s string) bool { return strings.HasSuffix(s, "\r") }
		if len(x) == len(y) {
			for i := range x {
				if crlf(x[i]) != crlf(y[i]) {
					return true
				}
			}
			continue
		}
		// With unequal replacement lengths, mixed line endings cannot be
		// aligned reliably. Require a consistent style across both sides.
		want := crlf(x[0])
		differs := func(s string) bool { return crlf(s) != want }
		if slices.ContainsFunc(x, differs) || slices.ContainsFunc(y, differs) {
			return true
		}
	}
	return false
}

func (f *File) anchor(start, end int) {
	if n := len(f.Lines); n != 0 && start <= f.Lines[n-1][1]+1 {
		f.Lines[n-1][1] = max(f.Lines[n-1][1], end)
		return
	}
	f.Lines = append(f.Lines, [2]int{start, end})
}

// Positions are zero-based offsets between lines. Git uses the preceding
// line's number for an empty side of a hunk.
type hunk struct{ old, removed, new, added int }

var hunkRE = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@`)

func position(start, count []byte, limit int) (int, int, bool) {
	i, err := strconv.Atoi(string(start))
	if err != nil {
		return 0, 0, false
	}
	n := 1
	if count != nil {
		n, err = strconv.Atoi(string(count))
	}
	if n != 0 {
		i--
	}
	return i, n, err == nil && i >= 0 && i <= limit && n <= limit-i
}

// Get zero-context edits between the two blobs. Construct the displayed
// diff and quotes from object bytes, independently of Git's header text.
func (g git) hunks(c change, old, new []string) ([]hunk, error) {
	if c.old == "" || c.new == "" {
		if len(old)+len(new) == 0 {
			return nil, nil
		}
		return []hunk{{0, len(old), 0, len(new)}}, nil
	}
	patch, err := g.read("", 4*maxBlob, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-color",
		"--no-relative", "--diff-algorithm=myers", "--inter-hunk-context=0", "--text", "--unified=0", c.old, c.new, "--")
	if err != nil {
		return nil, err
	}
	var hunks []hunk
	var a, b int
	for row := range bytes.Lines(patch) {
		if !bytes.HasPrefix(row, []byte("@@ ")) {
			continue
		}
		m := hunkRE.FindSubmatch(row)
		if m == nil {
			return nil, errGit
		}
		o, removed, ok1 := position(m[1], m[2], len(old))
		n, added, ok2 := position(m[3], m[4], len(new))
		if !ok1 || !ok2 || o < a || n < b || removed+added == 0 || !slices.Equal(old[a:o], new[b:n]) {
			return nil, errGit
		}
		hunks = append(hunks, hunk{o, removed, n, added})
		a, b = o+removed, n+added
	}
	if len(hunks) == 0 || !slices.Equal(old[a:], new[b:]) {
		return nil, errGit
	}
	return hunks, nil
}

type prompt struct {
	strings.Builder
	files     []string
	clipped   bool // Current file reached the byte limit. Reset on flush.
	truncated bool // Any loss, including earlier files and shortened lines.
}

const clipped = "[… diff clipped, read remaining files in checkout …]\n"

func (p *prompt) add(s string) {
	if p.clipped {
		return
	}
	if p.Len()+len(s)+len(clipped) > maxPrompt {
		p.clipped = true
		p.truncated = true
		return
	}
	p.WriteString(s)
}

func (p *prompt) flush() {
	if p.Len() == 0 {
		return
	}
	if p.clipped {
		p.WriteString(clipped)
	}
	p.files = append(p.files, p.String())
	p.Reset()
	p.clipped = false
}

// A large early file must not crowd smaller changes out of the prompt. Keep
// short excerpts whole, then share the remaining bytes among larger files.
// With hundreds of files, prefer useful excerpts over a list of partial paths.
func (p *prompt) finish() string {
	p.flush()
	lengths := make([]int, len(p.files))
	total := 0
	for i, s := range p.files {
		lengths[i] = len(s)
		total += len(s)
	}
	if total <= maxPrompt {
		return strings.Join(p.files, "")
	}
	p.truncated = true
	slices.Sort(lengths)
	left := maxPrompt - len(clipped)
	share := 0
	for i, n := range lengths {
		share = left / (len(lengths) - i)
		if n > share {
			break
		}
		left -= n
	}
	share = max(share, 768)
	var out strings.Builder
	for _, s := range p.files {
		limit := min(share, maxPrompt-len(clipped)-out.Len())
		if len(s) > limit {
			const cut = "…\n"
			if limit < len(cut) {
				break
			}
			i := strings.LastIndexByte(s[:limit-len(cut)], '\n')
			if i < 0 {
				continue
			}
			s = s[:i+1] + cut
		}
		out.WriteString(s)
	}
	out.WriteString(clipped)
	return out.String()
}

func (p *prompt) header(c change) {
	p.flush()
	a, b := "a/"+c.path, "b/"+c.path
	if strings.ContainsAny(c.path, " \"") {
		a, b = strconv.Quote(a), strconv.Quote(b)
	}
	if c.old == "" {
		a = "/dev/null"
	}
	if c.new == "" {
		b = "/dev/null"
	}
	p.add("--- " + a + "\n+++ " + b + "\n")
	if c.oldMode != c.newMode {
		p.add("mode " + c.oldMode + " -> " + c.newMode + "\n")
	}
}

// Keep revision metadata separate from numbered source and trusted quotes.
func (p *prompt) gitlink(c change) {
	p.add("[Submodule pointer only. External contents were not inspected. Human verification required.]\n")
	if c.oldMode == gitlinkMode {
		p.add("base gitlink " + c.old + "\n")
	}
	if c.newMode == gitlinkMode {
		p.add("head gitlink " + c.new + "\n")
	}
}

func (p *prompt) line(mark byte, n int, s string) {
	s = strings.TrimSuffix(s, "\r")
	if len(s) > 512 {
		p.truncated = true
		i := 512
		for !utf8.RuneStart(s[i]) {
			i--
		}
		s = s[:i] + "…"
	}
	if strings.IndexFunc(s, func(r rune) bool { return r != '\t' && !unicode.IsPrint(r) }) >= 0 {
		s = strconv.Quote(s)
	}
	p.add(fmt.Sprintf("%c%d|%s\n", mark, n+1, s))
}

func (p *prompt) render(old, new []string, hunks []hunk) {
	for i := 0; i < len(hunks) && !p.clipped; {
		first := hunks[i]
		end := i + 1
		for end < len(hunks) && hunks[end].new-(hunks[end-1].new+hunks[end-1].added) <= 4 {
			end++
		}
		last := hunks[end-1]
		before := min(2, first.old, first.new)
		after := min(2, len(old)-last.old-last.removed, len(new)-last.new-last.added)
		o, n := first.old-before, first.new-before
		oe, ne := last.old+last.removed+after, last.new+last.added+after
		p.add(fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", min(o+1, oe), oe-o, min(n+1, ne), ne-n))
		for _, h := range hunks[i:end] {
			for ; n < h.new && !p.clipped; n++ {
				p.line(' ', n, new[n])
			}
			for j := h.old; j < h.old+h.removed && !p.clipped; j++ {
				p.line('-', j, old[j])
			}
			for ; n < h.new+h.added && !p.clipped; n++ {
				p.line('+', n, new[n])
			}
			if p.clipped {
				return
			}
		}
		for ; n < ne && !p.clipped; n++ {
			p.line(' ', n, new[n])
		}
		i = end
	}
}
