package changes

import (
	"cmp"
	"slices"
)

type fileInput struct {
	old, current []byte
	omission     string
}

// Reserve whole file pairs, including both sides of edits. A path counts
// each time it occurs, even if another path has the same Git object. When
// the total is too large, smaller pairs fit first. Ties retain Git order.
// This changes only which files fit, never presentation or anchor order.
func reserveFiles(inputs []fileInput, costs []int, budget int, reason string) {
	var order []int
	for i, cost := range costs {
		if cost > 0 && inputs[i].omission == "" {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(costs[a], costs[b]) })
	for _, i := range order {
		if costs[i] > budget {
			inputs[i].omission = reason
			continue
		}
		budget -= costs[i]
	}
}

// Ask Git for all sizes before expanding any blob. Never spend the
// remaining budget on just one side of a change that cannot be read.
func (g git) fileInputs(edits []change, allowMissing bool) ([]fileInput, map[string]int, error) {
	sizes, err := g.inspectSizes(blobIDs(edits, false), allowMissing)
	if err != nil {
		return nil, nil, err
	}
	inputs := make([]fileInput, len(edits))
	costs := make([]int, len(edits))
	for i, edit := range edits {
		c := edit.source()
		a, before := sizes[c.old]
		z, after := sizes[c.new]
		switch {
		case !c.regular():
			inputs[i].omission = "unsupported"
		case c.old == c.new:
			// Pointer or mode changes need no file contents.
		case !before || !after:
			inputs[i].omission = "missing"
		case a > maxBlob || z > maxBlob:
			inputs[i].omission = "size"
		default:
			costs[i] = a + z
		}
	}
	reserveFiles(inputs, costs, maxTotal, "size")
	var selected []change
	for i, edit := range edits {
		if inputs[i].omission == "" {
			selected = append(selected, edit)
		}
	}
	blobs, err := g.inspectBlobs(blobIDs(selected, false), sizes, maxBlob, maxTotal, allowMissing)
	if err != nil {
		return nil, nil, err
	}
	clear(costs)
	for i, edit := range edits {
		c := edit.source()
		if inputs[i].omission != "" || c.old == c.new {
			continue
		}
		a, aok := blobs[c.old]
		b, bok := blobs[c.new]
		if !aok || !bok {
			if !allowMissing {
				return nil, nil, errGit
			}
			inputs[i].omission = "missing"
			continue
		}
		if !text(a) || !text(b) {
			inputs[i].omission = "binary"
			continue
		}
		inputs[i].old, inputs[i].current = a, b
		costs[i] = lineCount(a) + lineCount(b)
	}
	reserveFiles(inputs, costs, maxLines, "lines")
	return inputs, sizes, nil
}

// The initial pass reserves entire file pairs. A one-line fix at the end
// of a large file can exceed those limits despite producing a tiny review.
// A second lane reads modified text pairs one at a time and keeps only
// verified hunks and independent copies of the HEAD citations. Aggregate
// readers and historical comparisons retain their original bounds.
const maxEditedBlob = 8 << 20

type editBudget struct{ read, evidence, rows int }

func newEditBudget() editBudget {
	return editBudget{read: 128 << 20, evidence: maxTotal, rows: maxLines}
}

func (b *editBudget) recover(g git, c change, sizes map[string]int, original fileInput) (fileInput, error) {
	if c.old == "" || c.new == "" || c.old == c.new || !c.regular() || c.moved {
		return original, nil
	}
	a, before := sizes[c.old]
	z, after := sizes[c.new]
	if !before || !after {
		return fileInput{}, errGit
	}
	if max(a, z) > maxEditedBlob || a+z > b.read {
		return original, nil
	}
	b.read -= a + z
	input := original
	if input.omission == "size" {
		blobs, err := g.inspectBlobs([]string{c.old, c.new}, sizes, maxEditedBlob, a+z, true)
		if err != nil {
			return fileInput{}, err
		}
		if _, ok := blobs[c.old]; !ok {
			return fileInput{omission: "missing"}, nil
		}
		if _, ok := blobs[c.new]; !ok {
			return fileInput{omission: "missing"}, nil
		}
		input.old, input.current = blobs[c.old], blobs[c.new]
	}
	if !text(input.old) || !text(input.current) {
		return fileInput{omission: "binary"}, nil
	}
	if max(lineCount(input.old), lineCount(input.current)) > maxLines {
		return fileInput{omission: "lines"}, nil
	}
	input.omission = ""
	return input, nil
}

// Charge complete changed rows and surviving anchors. The normal pass
// planner still has to fit every rendered row and screen every section.
func (b *editBudget) keep(old, head []string, hunks []hunk) bool {
	left := *b
	charge := func(lines []string) {
		left.rows -= len(lines)
		for _, s := range lines {
			left.evidence -= len(s) + 1
		}
	}
	for _, h := range hunks {
		charge(old[h.old : h.old+h.removed])
		charge(head[h.new : h.new+h.added])
		if h.added == 0 && len(head) > 0 {
			n := min(h.new, len(head)-1)
			charge(head[n : n+1])
		}
		if left.evidence < 0 || left.rows < 0 {
			return false
		}
	}
	*b = left
	return true
}
