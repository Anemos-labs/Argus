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
func (g git) fileInputs(edits []change) ([]fileInput, error) {
	sizes, err := g.blobSizes(blobIDs(edits, false))
	if err != nil {
		return nil, err
	}
	inputs := make([]fileInput, len(edits))
	costs := make([]int, len(edits))
	for i, edit := range edits {
		c := edit.source()
		switch {
		case !c.regular():
			inputs[i].omission = "unsupported"
		case c.old == c.new:
			// Pointer or mode changes need no file contents.
		case sizes[c.old] > maxBlob || sizes[c.new] > maxBlob:
			inputs[i].omission = "size"
		default:
			costs[i] = sizes[c.old] + sizes[c.new]
		}
	}
	reserveFiles(inputs, costs, maxTotal, "size")
	var selected []change
	for i, edit := range edits {
		if inputs[i].omission == "" {
			selected = append(selected, edit)
		}
	}
	blobs, err := g.readBlobs(blobIDs(selected, false), sizes, maxBlob, maxTotal)
	if err != nil {
		return nil, err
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
			return nil, errGit
		}
		if !text(a) || !text(b) {
			inputs[i].omission = "binary"
			continue
		}
		inputs[i].old, inputs[i].current = a, b
		costs[i] = lineCount(a) + lineCount(b)
	}
	reserveFiles(inputs, costs, maxLines, "lines")
	return inputs, nil
}
