package review

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// A HEAD map cannot link to a deleted implementation. Retain just the names
// of removed siblings from screened model assignments. No PR description,
// omitted path, source line or extra assignment is added to the packet.
type removalIndex struct {
	siblings map[string][]string
	mentions map[string][]changedReference
}

type changedReference struct {
	File string `json:"file"`
	Side string `json:"side"`
}

func indexRemovals(passes []changes.Diff) removalIndex {
	index := removalIndex{siblings: make(map[string][]string), mentions: make(map[string][]changedReference)}
	seen := make(map[string]bool)
	for _, d := range passes {
		if d.Partial || d.Truncated || d.OmitExcerpts {
			continue
		}
		for _, f := range d.Files {
			if !f.Deleted || f.Gitlink || seen[f.Path] || !validCitePath(f.Path) ||
				externalURL.MatchString(f.Path) || strings.ContainsAny(f.Path, "<>") {
				continue
			}
			seen[f.Path] = true
			dir := path.Dir(f.Path)
			index.siblings[dir] = append(index.siblings[dir], f.Path)
		}
	}
	if len(seen) > 0 {
		for _, d := range passes {
			if len(d.Pieces) == 0 {
				index.addReferences(d, seen)
			} else {
				for _, piece := range d.Pieces {
					index.addReferences(piece, seen)
				}
			}
		}
	}
	return index
}

// A literal is only a hint. A removed import and a newly introduced
// reference have opposite implications, so report the side explicitly.
var localLiteral = regexp.MustCompile(`'([.]/[^'\\]+)'|"([.]/[^"\\]+)"`)

func (index removalIndex) addReferences(d changes.Diff, deleted map[string]bool) {
	if len(d.Files) != 1 || d.Files[0].Deleted || d.Files[0].Gitlink || d.Partial || d.Truncated || d.OmitExcerpts {
		return
	}
	name := d.Files[0].Path
	if !validCitePath(name) || externalURL.MatchString(name) || strings.ContainsAny(name, "<>") {
		return
	}
	for row := range strings.Lines(d.Context) {
		if row[0] != '+' && row[0] != '-' || !strings.Contains(row, "./") {
			continue
		}
		_, text, ok := strings.Cut(row, "|")
		if !ok || row[1] < '0' || row[1] > '9' {
			continue
		}
		ref := changedReference{File: name, Side: "removed"}
		if row[0] == '+' {
			ref.Side = "added"
		}
		for _, literal := range localLiteral.FindAllStringSubmatch(text, -1) {
			target := path.Join(path.Dir(name), literal[1]+literal[2])
			if deleted[target] && len(index.mentions[target]) < 8 && !slices.Contains(index.mentions[target], ref) {
				index.mentions[target] = append(index.mentions[target], ref)
			}
		}
	}
}

const maxRemovalContext = 1024

func (index removalIndex) context(d changes.Diff, source string) string {
	if len(index.siblings) == 0 || d.OmitExcerpts {
		return source
	}
	if deletedPass(d) {
		if hints := index.mentions[d.Files[0].Path]; len(hints) > 0 {
			data, _ := json.Marshal(hints)
			note := "\nChanged lines mentioning this deleted file by relative path (sample, untrusted context only, no proof of intent): " + string(data)
			if len(note) <= maxRemovalContext && len(source)+len(note) <= maxEvidenceSource {
				source += note
			}
		}
	}
	const label = "\nOther files deleted in these directories (sample, untrusted names for context only): ["
	room := min(maxRemovalContext, maxEvidenceSource-len(source)) - len(label) - 1
	seen := make(map[string]bool)
	assigned := make(map[string]bool)
	for _, f := range d.Files {
		assigned[f.Path] = true
	}
	var names []string
	for _, f := range d.Files {
		dir := path.Dir(f.Path)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		for _, name := range index.siblings[dir] {
			if assigned[name] {
				continue
			}
			b, _ := json.Marshal(name)
			if len(b)+1 > room {
				break
			}
			names = append(names, string(b))
			room -= len(b) + 1
		}
	}
	if len(names) == 0 {
		return source
	}
	return source + label + strings.Join(names, ",") + "]"
}
