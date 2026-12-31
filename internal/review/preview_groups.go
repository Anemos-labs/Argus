package review

import (
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// GroupPreview contains indices in the local report's changes array.
// Never copy raw context, private screening matches or patch text here.
type GroupPreview struct {
	Passes  []PassPreview `json:"passes"`
	Links   [][2]int      `json:"links"` // Caller, dependency
	Across  int           `json:"across"`
	Limited bool          `json:"limited,omitempty"`
}

type PassPreview struct {
	OtherFilesOnly bool   `json:"otherFilesOnly,omitempty"`
	Changes        []int  `json:"changes"`
	NoExcerpts     string `json:"noExcerpts,omitempty"`
}

func previewGroups(d changes.Diff, passes []changes.Diff, links []codemap.Link, limited bool) *GroupPreview {
	out := &GroupPreview{Links: [][2]int{}, Limited: limited}
	indices := make(map[string]int, len(d.Files))
	for i, f := range d.Files {
		indices[f.Path] = i
	}
	assigned := make(map[int]int, len(indices))
	for i, p := range passes {
		row := PassPreview{Changes: make([]int, 0, len(p.Files))}
		switch {
		case otherFilesOnly(p):
			// A deletion has no current file to sample in the first place.
			row.OtherFilesOnly = p.OmitExcerpts
		case p.OmitExcerpts:
			row.NoExcerpts = "screened"
		case len(p.Context) > maxEvidenceDiff:
			row.NoExcerpts = "size"
		}
		for _, f := range p.Files {
			id, ok := indices[f.Path]
			if !ok {
				return nil
			}
			row.Changes = append(row.Changes, id)
			if _, seen := assigned[id]; seen {
				assigned[id] = -1 // different sections may be in different passes
			} else {
				assigned[id] = i
			}
		}
		out.Passes = append(out.Passes, row)
	}

	// A file-level link cannot identify which section supplies the edit.
	// Count only unambiguous pairs between singly assigned files.
	for _, l := range links {
		src, hasSrc := indices[l.From]
		dst, hasDst := indices[l.To]
		a, from := assigned[src]
		b, to := assigned[dst]
		if !hasSrc || !hasDst || src == dst || !from || !to || a < 0 || b < 0 {
			continue
		}
		out.Links = append(out.Links, [2]int{src, dst})
		if a != b {
			out.Across++
		}
	}
	return out
}
