package briefing

import "bytes"

// RelatedSelection keeps ranked candidates long enough to identify useful
// locations beyond the first excerpts. A pass retains only Selection and
// the suggested coordinates, never these lists or a second copy of source.
type RelatedSelection struct {
	Selection
	source, tests []candidate
}

type Suggestion struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

func (s Suggestion) Lookup() Lookup { return Lookup{Path: s.Path, Line: s.Line} }

const MaxSuggestions = 12

// Avoid pointing readers at a file header or an import when the code
// using the name may be hundreds of lines later. These are text hints,
// not an attempt to parse a language or resolve a call.
func codeLine(data []byte, pos int) bool {
	if pos < 0 || pos >= len(data) {
		return false
	}
	start := bytes.LastIndexByte(data[:pos], '\n') + 1
	line := bytes.TrimSpace(data[start:lineEnd(data, start)])
	if len(line) == 0 {
		return false
	}
	for _, prefix := range []string{"//", "#", "/*", "* ", "<!--", "-- ", "import ", "from ", "package ", "using ", "use "} {
		if bytes.HasPrefix(line, []byte(prefix)) {
			return false
		}
	}
	return true
}

// Try the same name further down the file before falling back to other
// related words. Skip the rest of the current line each time.
func (s symbol) nextCode(data []byte, pos int) int {
	for range 8 {
		next := lineEnd(data, pos)
		offset, _ := s.find(data[next:])
		if offset < 0 {
			break
		}
		pos = next + offset
		if codeLine(data, pos) {
			return pos
		}
	}
	return -1
}

// Suggestions alternates related code and tests outside the PR. Limit the
// work even when many candidates have an oversized line. Only locations
// that fit a normal lookup on their own can be offered. The final requests
// will still compete for space and pass through Resolve.
func (s RelatedSelection) Suggestions(prior []Span, room int) []Suggestion {
	if room < 128 || len(prior) >= maxOutputFiles {
		return nil
	}
	var result []Suggestion
	// Skip shown ranges independently. A long run of already supplied
	// tests shouldn't let a dozen new callers take every place.
	next := func(group []candidate) []candidate {
		for i, p := range group {
			if !p.linked {
				continue
			}
			if !codeLine(p.f.data, p.offset) || isGuide(p.f.name) {
				continue
			}
			line := 1 + bytes.Count(p.f.data[:p.offset], []byte{'\n'})
			suggestion := Suggestion{Kind: p.kind, Path: p.f.name, Line: line}
			if !suggestion.Lookup().Valid() || includes(prior, p.f.name, "", line) {
				continue
			}
			if _, row := p.window(min(room, 2048)); len(row) == 0 {
				continue
			}
			if p.calls != 0 && p.kind == "source" {
				suggestion.Kind = "caller"
			}
			result = append(result, suggestion)
			return group[i+1:]
		}
		return nil
	}
	const scanLimit = maxOutputFiles + 2*MaxSuggestions
	code, tests := s.source[:min(len(s.source), scanLimit)], s.tests[:min(len(s.tests), scanLimit)]
	for len(code)+len(tests) > 0 && len(result) < MaxSuggestions {
		code = next(code)
		if len(result) < MaxSuggestions {
			tests = next(tests)
		}
	}
	return result
}
