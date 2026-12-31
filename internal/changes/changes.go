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
	// addedLines binds a complete addition to the original Git object.
	addedLines int
	// True only for C# pairs without possible multiline strings or block comments.
	plainCS bool
	Path    string
	Lines   [][2]int
	// Omission identifies the first failed inventory step for a named path.
	// Unrepresentable paths stay anonymous. The inventory can be incomplete
	// even when no file has a recorded omission.
	Omission string `json:"-"`
	// Redacted is set only on review assignments. Never credit full
	// coverage of the file, even when every visible section passes.
	Redacted bool `json:"-"`
	// IsolatedRows means every hidden line or block has a known end.
	// Reviewers can follow visible names into other screened files.
	// A prefix before a potentially multiline value lacks this mark.
	IsolatedRows bool `json:"-"`
	// DeletionAnchors lists surviving HEAD rows for pure removals. Like
	// Lines, it is a prompt hint only. Quote remains authoritative.
	DeletionAnchors []int `json:"-"`
	// Gitlink identifies a submodule pointer on either side of the change.
	// Only the pointer is present in this tree. External files are out of scope.
	Gitlink bool
	// These facts come from the original tree modes, before gitlinks are
	// separated from regular file content. They never authorize a review.
	Deleted     bool `json:"-"`
	ModeChanged bool `json:"-"`
	// Evidence requires actual added or modified text. Moving an identical
	// file, changing permissions or removing lines does not qualify.
	Evidence bool
}

// Partial flags incomplete source coverage. Truncated flags omitted paths,
// shortened excerpts and line-ending changes hidden by the prompt format.
// A context-only reader needs both flags to be false.
type Diff struct {
	// Pieces holds independently bounded, single-path review inputs. Keep
	// their source text in memory, outside serialized reports.
	Pieces   []Diff `json:"-"`
	Segments []Diff `json:"-"`
	// ContextOnly sections remain available for whole-file screening but
	// contain no changes or deletion anchors requiring a review assignment.
	ContextOnly  bool `json:"-"`
	LineTooLong  bool `json:"-"`
	OmitExcerpts bool `json:"-"` // keep optional source out of this packet, including retries
	// InventoryComplete excludes unsafe paths, unsupported types and resource
	// omissions. A fully read binary pair still counts as an inventoried path.
	InventoryComplete bool
	BinaryFiles       int
	Files             []File
	Partial           bool
	Truncated         bool
	Context           string
	quotes            map[string]map[int]string
	expanded          string // original mandatory rows for the larger single-change allowance
	compact           string // alternate rendering of a fully read, split file
	omittedGitlink    bool
	listedForReview   bool
}

// CanPlanReview allows independently complete files to be assigned when
// Git listed every path. Only the per-file reader can establish this for
// an incomplete diff. It never authorizes using partial aggregate text.
func (d Diff) CanPlanReview() bool {
	return d.InventoryComplete || d.listedForReview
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
	maxLines      = 400_000
	maxPrompt     = 24_000
	maxPromptLine = 512
)

// Read compares two full commit IDs. Supply the PR fork point as base.
func Read(ctx context.Context, dir, base, head string) (Diff, error) {
	return read(ctx, dir, base, head, readOptions{})
}

// ReadReview also retains one independent prompt for each supported change.
// A clipped aggregate preview does not reduce the coverage of these pieces.
func ReadReview(ctx context.Context, dir, base, head string) (Diff, error) {
	return ReadReviewEdits(ctx, dir, base, head, nil)
}

// ReadReviewEdits also visits lines replaced on the same path, using the
// exact base coordinates and the inclusive HEAD range of the edit. The
// observer can compare a saved anchor without retaining another copy of the
// file. Discard all matches if the read fails or the inventory is incomplete.
func ReadReviewEdits(ctx context.Context, dir, base, head string, replaced func(Position, string, [2]int)) (Diff, error) {
	return ReviewObservers{Replaced: replaced}.Read(ctx, dir, base, head)
}

// ReviewObservers can compare local evidence while the diff reader has
// both revisions in memory. Edited receives read-only text on a modified
// regular path with added lines. Never retain these slices, including
// subslices, after the call. They can contain unfiltered private source.
// Discard observations if Read fails or the inventory is incomplete.
type ReviewObservers struct {
	Replaced func(Position, string, [2]int)
	Edited   func(Snapshot)
}

func (o ReviewObservers) Read(ctx context.Context, dir, base, head string) (Diff, error) {
	return read(ctx, dir, base, head, readOptions{pieces: true, ReviewObservers: o})
}

type readOptions struct {
	pieces  bool
	tracker *lineTracker
	ReviewObservers
}

// JoinPieces combines a caller-sized batch without clipping its prompts.
// Only verified lines from the included files are carried into the batch.
func JoinPieces(pieces []Diff) Diff {
	d := Diff{InventoryComplete: true, quotes: make(map[string]map[int]string, len(pieces))}
	excerpts := make([]string, 0, len(pieces))
	for _, part := range pieces {
		excerpts = append(excerpts, part.Context)
		d.OmitExcerpts = d.OmitExcerpts || part.OmitExcerpts
		d.InventoryComplete = d.InventoryComplete && part.InventoryComplete
		d.Partial = d.Partial || part.Partial
		d.Truncated = d.Truncated || part.Truncated
		d.omittedGitlink = d.omittedGitlink || part.omittedGitlink
		d.BinaryFiles += part.BinaryFiles
		for _, f := range part.Files {
			f.Lines = slices.Clone(f.Lines)
			f.DeletionAnchors = slices.Clone(f.DeletionAnchors)
			d.Files = append(d.Files, f)
			if quotes := part.quotes[f.Path]; quotes != nil {
				d.quotes[f.Path] = quotes
			}
		}
	}
	d.Context = strings.Join(excerpts, "\n")
	if len(pieces) == 1 {
		d.expanded = pieces[0].expanded
	}
	return d
}

func read(ctx context.Context, dir, base, head string, opts readOptions) (Diff, error) {
	pieces, tracker := opts.pieces, opts.tracker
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
	inputs, sizes, err := g.fileInputs(edits, pieces)
	if err != nil {
		return Diff{}, err
	}
	extra := newEditBudget()
	d := Diff{Partial: skipped.partial, InventoryComplete: !skipped.partial,
		listedForReview: pieces && !skipped.partial, omittedGitlink: skipped.gitlink, quotes: make(map[string]map[int]string)}
	// Render each file once. The aggregate can later share its byte budget
	// across excerpts without shortening the independently bounded originals.
	all := prompt{truncated: skipped.partial}
	emit := func(f File, p *prompt, omission string) {
		if omission != "" {
			d.Partial = true
			p.add(omission)
		}
		excerpt := p.finish()
		all.files = append(all.files, excerpt)
		all.truncated = all.truncated || p.truncated
		if !pieces || omission != "" {
			return
		}
		f.Lines = slices.Clone(f.Lines)
		f.DeletionAnchors = slices.Clone(f.DeletionAnchors)
		part := Diff{InventoryComplete: true, Files: []File{f}, Context: excerpt, Truncated: p.truncated}
		if quotes := d.quotes[f.Path]; quotes != nil {
			part.quotes = map[string]map[int]string{f.Path: quotes}
		}
		d.Pieces = append(d.Pieces, part)
	}
	for i, c := range edits {
		if err := ctx.Err(); err != nil {
			return Diff{}, err
		}
		d.Files = append(d.Files, File{
			Path: c.path, Gitlink: c.gitlink(),
			Deleted:     c.regular() && c.old != "" && c.new == "",
			ModeChanged: c.oldMode != c.newMode,
		})
		f := &d.Files[len(d.Files)-1]
		var p prompt
		p.header(c)
		if f.Gitlink {
			p.gitlink(c)
			c = c.source()
		}
		input := inputs[i]
		recovered := false
		if pieces && !f.Gitlink && (input.omission == "size" || input.omission == "lines") {
			input, err = extra.recover(g, c, sizes, input)
			if err != nil {
				return Diff{}, err
			}
			recovered = input.omission == ""
		}
		if input.omission != "" {
			f.Omission = input.omission
			if input.omission == "binary" {
				d.BinaryFiles++
			} else {
				d.InventoryComplete = false
			}
			switch input.omission {
			case "missing":
				emit(*f, &p, "[Git could not supply the file contents]\n")
			case "unsupported":
				emit(*f, &p, "[unsupported file type]\n")
			case "size":
				emit(*f, &p, "[source exceeds byte limit]\n")
			default:
				emit(*f, &p, "[binary, invalid text or over limit]\n")
			}
			continue
		}
		if c.old == c.new {
			emit(*f, &p, "")
			continue
		}
		a, b := input.old, input.current
		oldLines, newLines := split(a), split(b)
		if pieces && !f.Gitlink && !c.moved && c.regular() && c.new != "" {
			if c.old == "" {
				f.addedLines = len(newLines)
			}
			if strings.HasSuffix(f.Path, ".cs") {
				f.plainCS = plainQuotes(a) && plainQuotes(b)
			}
		}
		hunks, err := g.hunks(c, oldLines, newLines)
		if errors.Is(err, errLarge) {
			d.InventoryComplete = false
			f.Omission = "diff"
			emit(*f, &p, "[diff over limit]\n")
			continue
		}
		if err != nil {
			return Diff{}, err
		}
		if recovered && !extra.keep(oldLines, newLines, hunks) {
			d.InventoryComplete = false
			f.Omission = "diff"
			emit(*f, &p, "[diff over limit]\n")
			continue
		}
		if tracker != nil && !f.Gitlink {
			tracker.changed(c.path, f.Deleted, len(oldLines), hunks)
		}
		hidden := hiddenEndings(a, b, oldLines, newLines, hunks)
		quotes := make(map[int]string)
		for _, h := range hunks {
			start, end := h.new+1, h.new+h.added
			if h.added > 0 {
				f.Evidence = !c.moved
				if opts.Replaced != nil && !hidden && !f.Gitlink && !c.moved {
					for n := h.old; n < h.old+h.removed; n++ {
						line := quoteLine(a, oldLines, n)
						opts.Replaced(Position{Path: c.path, Line: n + 1}, line, [2]int{start, end})
					}
				}
			} else if len(newLines) > 0 {
				start = min(start, len(newLines))
				end = start
				f.DeletionAnchors = append(f.DeletionAnchors, start)
			}
			if start <= end {
				f.anchor(start, end)
				for n := start; n <= end; n++ {
					q := quoteLine(b, newLines, n-1)
					if recovered {
						// Do not pin the entire large source for one short citation.
						q = strings.Clone(q)
					}
					quotes[n] = q
				}
			}
		}
		if opts.Edited != nil && f.Evidence && !hidden && !f.Gitlink && !c.moved && c.regular() && c.old != "" && c.new != "" {
			opts.Edited(Snapshot{Path: c.path, Before: a, After: b})
		}
		d.quotes[c.path] = quotes
		header := p.String()
		if hidden {
			p.truncated = true
		}
		p.render(oldLines, newLines, hunks)
		emit(*f, &p, "")
		if pieces && p.truncated {
			full := prompt{unabridged: true}
			if hidden {
				// The compact diff still tells callers it lost information.
				// Recover exact endings for the independently reviewed rows.
				// Keep the label on its row so splitting a large file cannot
				// separate a missing newline from the line it describes.
				full.endings = &lineEndings{old: unterminatedLine(a, oldLines), head: unterminatedLine(b, newLines)}
				header += "[Each numbered row starts with its line ending. NONE means no final newline. The label is not code.]\n"
			}
			full.render(oldLines, newLines, hunks)
			part := &d.Pieces[len(d.Pieces)-1]
			if !full.truncated {
				part.Segments = splitEvidence(header, full.String(), *f, quotes)
				if len(part.Segments) > 1 && !f.Deleted && !f.Gitlink {
					part.compact = compactContext(header, full.String(), quotes)
				}
			}
			if len(part.Segments) == 0 {
				// An optional row can be larger than a whole prompt. Render
				// again with only changed rows and required deletion anchors.
				core := prompt{unabridged: true, endings: full.endings, required: quotes}
				core.render(oldLines, newLines, hunks)
				if !core.truncated {
					part.Segments = requiredSections(header, core.String(), *f, quotes)
					part.LineTooLong = len(part.Segments) == 0
				}
			}
		}
	}
	if tracker != nil && !skipped.partial {
		if err := tracker.verifyUnchanged(g, base, edits); err != nil {
			return Diff{}, err
		}
	}
	if ctx.Err() != nil {
		return Diff{}, ctx.Err()
	}
	d.Context = all.finish()
	d.Truncated = all.truncated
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

// Treat a CR as part of the line ending only when followed by LF.
// Anchors, replacements and earlier-line matching use the same quote.
func quoteLine(raw []byte, lines []string, i int) string {
	if i+1 < len(lines) || raw[len(raw)-1] == '\n' {
		return strings.TrimSuffix(lines[i], "\r")
	}
	return lines[i]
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
	files      []string
	endings    *lineEndings
	required   map[int]string
	unabridged bool
	clipped    bool // Current file reached the byte limit. Reset on flush.
	truncated  bool // Any loss, including earlier files and shortened lines.
}

const clipped = "[… diff clipped, read remaining files in checkout …]\n"

func (p *prompt) add(s string) {
	if p.clipped {
		return
	}
	limit := maxPrompt
	if p.unabridged {
		limit = 4 * maxBlob
	}
	if p.Len()+len(s)+len(clipped) > limit {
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
	p.add("[Submodule pointer only. External contents were not inspected.]\n")
	if c.oldMode == gitlinkMode {
		p.add("base gitlink " + c.old + "\n")
	}
	if c.newMode == gitlinkMode {
		p.add("head gitlink " + c.new + "\n")
	}
}

// A zero index here means there is no unterminated row. Other indexes
// use the same one-based numbering as the prompt.
type lineEndings struct{ old, head int }

func unterminatedLine(raw []byte, lines []string) int {
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		return len(lines)
	}
	return 0
}

func (p *prompt) line(mark byte, n int, s string) {
	if p.required != nil && mark == ' ' {
		if _, ok := p.required[n+1]; !ok {
			return
		}
	}
	label := ""
	if p.endings != nil {
		missing := p.endings.head
		if mark == '-' {
			missing = p.endings.old
		}
		switch {
		case n+1 == missing:
			// Keep a final bare CR as data. It will be quoted below.
			label = "[NONE] "
		case strings.HasSuffix(s, "\r"):
			s, label = strings.TrimSuffix(s, "\r"), "[CRLF] "
		default:
			label = "[LF] "
		}
	} else {
		s = strings.TrimSuffix(s, "\r")
	}
	if !p.unabridged && len(s) > maxPromptLine {
		p.truncated = true
		i := maxPromptLine
		for !utf8.RuneStart(s[i]) {
			i--
		}
		s = s[:i] + "…"
	}
	if strings.IndexFunc(s, func(r rune) bool { return r != '\t' && !unicode.IsPrint(r) }) >= 0 {
		s = strconv.Quote(s)
	}
	p.add(fmt.Sprintf("%c%d|%s%s\n", mark, n+1, label, s))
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

// A simple line scan cannot identify the end of a value after a block
// comment, a conditional directive, or a verbatim, interpolated or raw
// string. Inspect both complete blobs. False negatives only reduce coverage.
func plainQuotes(b []byte) bool {
	return len(b) <= 512<<10 && !bytes.ContainsAny(b, "#") && !bytes.Contains(b, []byte("/*")) &&
		!bytes.Contains(b, []byte(`"""`)) && !bytes.Contains(b, []byte(`@"`)) && !bytes.Contains(b, []byte(`$"`))
}

// AddedLines is nonzero only for a new text file. Callers still have to
// require an exact quote for each physical line of that file.
func (f File) AddedLines() int { return f.addedLines }

// PlainCS reports whether both original C# blobs passed the simple syntax check.
func (f File) PlainCS() bool { return f.plainCS }
