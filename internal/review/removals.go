package review

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// A HEAD map cannot link to a deleted implementation. Retain just the names
// of removed siblings from screened model assignments. No PR description,
// omitted path, source line or extra assignment is added to the packet.
type removalIndex map[string][]string

func indexRemovals(passes []changes.Diff) removalIndex {
	index := make(removalIndex)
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
			index[dir] = append(index[dir], f.Path)
		}
	}
	return index
}

const maxRemovalContext = 1024

func (index removalIndex) context(d changes.Diff, source string) string {
	if len(index) == 0 || d.OmitExcerpts {
		return source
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
		for _, name := range index[dir] {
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
