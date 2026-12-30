package changes

import (
	"context"
	"errors"
	"strings"
)

// FollowShifts follows distinct lines from a locally available ancestor to
// a later commit on the same path. Only unedited lines outside Git's edit
// ranges can qualify. The callback sees the later commit's line so callers
// can recheck a private anchor without retaining old file contents.
// Discard the entire result on error.
func FollowShifts(ctx context.Context, dir, ancestor, current string, points []Position, visit func(Position, Position, string)) error {
	if len(points) == 0 || len(points) > 100 || visit == nil {
		return errors.New("changes: invalid shift selection")
	}
	paths := map[string][]int{}
	for _, p := range points {
		if !validPath(p.Path) || p.Line < 1 {
			return errors.New("changes: invalid shift position")
		}
		paths[p.Path] = append(paths[p.Path], p.Line)
	}
	ancestor, current = strings.ToLower(ancestor), strings.ToLower(current)
	g, err := openGit(ctx, dir, ancestor, current)
	if err != nil {
		return err
	}
	base, err := g.read("", 256, "merge-base", "--all", ancestor, current)
	if err != nil {
		return err
	}
	if string(base) != ancestor+"\n" {
		return nil
	}
	pairs, partial, err := g.selectedPairs(ancestor, current, func(path string) bool { return len(paths[path]) > 0 })
	if err != nil {
		return err
	}
	if partial {
		return errLarge
	}
	left := maxLines
	for _, p := range pairs {
		c := p.edit
		if c.old == "" || c.new == "" || c.old == c.new {
			continue
		}
		left -= lineCount(p.before) + lineCount(p.after)
		if left < 0 {
			return errLarge
		}
		old, now := split(p.before), split(p.after)
		hunks, err := g.hunks(c, old, now)
		if err != nil {
			return err
		}
		if hiddenEndings(p.before, p.after, old, now, hunks) {
			continue
		}
		// Count just the requested texts. A surviving line must occur
		// once on each side, even when Git chose a plausible alignment.
		occurrences := make(map[string]int)
		type shift struct {
			from, to int
			quote    string
		}
		var shifts []shift
		for _, line := range paths[c.path] {
			if err := ctx.Err(); err != nil {
				return err
			}
			if line > len(old) {
				continue
			}
			pos := relocate(line, hunks)
			if pos.Status != "shifted" || pos.Current < 1 || pos.Current > len(now) || old[line-1] != now[pos.Current-1] {
				continue
			}
			quote := quoteLine(p.after, now, pos.Current-1)
			if strings.TrimSpace(quote) == "" || quote != quoteLine(p.before, old, line-1) {
				continue
			}
			occurrences[quote] = 0
			shifts = append(shifts, shift{line, pos.Current, quote})
		}
		if len(shifts) == 0 {
			continue
		}
		countLines(p.before, old, occurrences)
		countLines(p.after, now, occurrences)
		for _, s := range shifts {
			if occurrences[s.quote] == 2 {
				visit(Position{c.path, s.from}, Position{c.path, s.to}, s.quote)
			}
		}
	}
	return ctx.Err()
}

func countLines(raw []byte, lines []string, counts map[string]int) {
	for i := range lines {
		quote := quoteLine(raw, lines, i)
		if _, ok := counts[quote]; ok {
			counts[quote]++
		}
	}
}
