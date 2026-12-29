package supply

import (
	"path"
	"regexp"
	"strings"
)

// Only direct children of this exact root have a workflow label. The
// repository's filename, job names and step IDs stay out of the result.
func actionsFilename(name string) string {
	base, ok := strings.CutPrefix(name, ".github/workflows/")
	if !ok || len(name) > 4096 || strings.ContainsAny(base, "/\\:") || strings.TrimSpace(base) != base {
		return ""
	}
	for _, c := range base {
		if c < ' ' || c > '~' {
			return ""
		}
	}
	ext := path.Ext(base)
	if base == ext || ext != ".yml" && ext != ".yaml" {
		return ""
	}
	return "workflow" + ext
}

var (
	actionID      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)
	actionLiteral = regexp.MustCompile(`^[A-Za-z0-9_./][A-Za-z0-9_ ./+@()-]*$`)
	actionTag     = regexp.MustCompile(`^v?` + number + `(\.` + number + `){0,2}$`)
)

// Apply display filters to both separator spellings. Preserve the actual
// separators for matching because tool_name and tool-name can differ.
func actionComponent(name string) bool {
	if strings.EqualFold(name, "localhost") || !component(name) {
		return false
	}
	return (!strings.Contains(name, "_") || component(strings.ReplaceAll(name, "_", "-"))) &&
		(!strings.Contains(name, "-") || component(strings.ReplaceAll(name, "-", "_")))
}

func actionPin(value string) (pin, bool) {
	pkg, ref, ok := strings.Cut(value, "@")
	owner, repo, split := strings.Cut(pkg, "/")
	if !ok || !split || len(owner) > 39 || strings.ContainsAny(owner, "._") ||
		strings.ContainsAny(repo, "./") || !actionComponent(owner) || !actionComponent(repo) {
		return pin{}, false
	}
	p := pin{name: strings.ToLower(pkg)}
	switch {
	case actionTag.MatchString(ref):
		p.version = ref
	case len(ref) == 40 && strings.Trim(ref, "0123456789abcdefABCDEF") == "":
		p.version, p.checksum = "commit", strings.ToLower(ref)
	default:
		return pin{}, false
	}
	return p, true
}

// This recognizes a small indentation grammar, not general YAML. A field
// has either a one-line literal or a block of more-indented fields. A dash
// can only introduce a step at column seven. Unsupported syntax anywhere
// invalidates the file, even after an otherwise displayable declaration.
type actionLine struct {
	indent     int
	first      bool
	key, value string
}

func actionField(text string) (actionLine, bool) {
	part := strings.TrimLeft(text, " ")
	f := actionLine{indent: len(text) - len(part)}
	if f.indent > 10 || f.indent%2 != 0 {
		return f, false
	}
	part, f.first = strings.CutPrefix(part, "- ")
	if f.first && f.indent != 6 {
		return f, false
	}
	key, value, found := strings.Cut(part, ":")
	if !found || !actionID.MatchString(key) || value != "" && value[0] != ' ' {
		return f, false
	}
	f.key = key
	f.value = strings.TrimLeft(value, " ")
	if f.value == "" {
		return f, true
	}
	// Only matched, unescaped single-line quotes can surround a literal.
	if q := f.value[0]; q == '\'' || q == '"' {
		if len(f.value) < 2 || f.value[len(f.value)-1] != q {
			return f, false
		}
		f.value = f.value[1 : len(f.value)-1]
	}
	return f, actionLiteral.MatchString(f.value)
}

func (s *snapshot) parseActions(data []byte) bool {
	if len(data) > MaxInputBytes {
		return false
	}
	var lines []actionLine
	for text := range strings.SplitSeq(string(data), "\n") {
		if len(text) > 8192 {
			return false
		}
		text = strings.TrimSuffix(text, "\r")
		for _, c := range text {
			if c < ' ' || c > '~' {
				return false
			}
		}
		if prefix, _, found := strings.Cut(text, "#"); found {
			if prefix != "" && !strings.HasSuffix(prefix, " ") {
				return false
			}
			text = prefix
		}
		text = strings.TrimRight(text, " ")
		if text == "" {
			continue
		}
		f, ok := actionField(text)
		if !ok || len(lines) >= maxRecords {
			return false
		}
		lines = append(lines, f)
	}
	jobs := false
	valid := actionFields(lines, 0, func(f actionLine, children []actionLine) bool {
		switch f.key {
		case "name", "run-name":
			return f.value != ""
		case "on":
			return f.value != "" || actionFields(children, 2, func(event actionLine, body []actionLine) bool {
				return event.value == "" && len(body) == 0
			})
		case "env", "permissions":
			return actionSettings(f, children)
		case "jobs":
			jobs = true
			return actionFields(children, 2, func(job actionLine, body []actionLine) bool {
				return s.actionJob(job.key, body)
			})
		}
		return false
	})
	return valid && jobs
}

// Check duplicate keys and exact child boundaries in every accepted map.
// A scalar cannot own child lines or continue onto another physical line.
func actionFields(lines []actionLine, indent int, visit func(actionLine, []actionLine) bool) bool {
	seen := make(map[string]bool)
	for len(lines) > 0 {
		f := lines[0]
		key := strings.ToLower(f.key)
		if f.first || f.indent != indent || seen[key] {
			return false
		}
		seen[key] = true
		n := 1
		for n < len(lines) && lines[n].indent > indent {
			n++
		}
		if f.value != "" && n > 1 || !visit(f, lines[1:n]) {
			return false
		}
		lines = lines[n:]
	}
	return len(seen) > 0
}

func actionSettings(f actionLine, children []actionLine) bool {
	if f.value != "" {
		return f.key == "permissions"
	}
	return actionFields(children, f.indent+2, func(item actionLine, _ []actionLine) bool {
		return !strings.EqualFold(item.key, "uses") && item.value != ""
	})
}

func (s *snapshot) actionJob(job string, lines []actionLine) bool {
	steps := false
	valid := actionFields(lines, 4, func(f actionLine, children []actionLine) bool {
		switch f.key {
		case "name", "runs-on", "needs", "if", "timeout-minutes", "continue-on-error":
			return f.value != ""
		case "permissions", "env":
			return actionSettings(f, children)
		case "steps":
			steps = len(children) > 0
			ids := map[string]bool{}
			for len(children) > 0 {
				if !children[0].first {
					return false
				}
				n := 1
				for n < len(children) && children[n].indent > 6 {
					n++
				}
				// "- key:" starts a mapping whose fields begin at column nine.
				children[0].indent, children[0].first = 8, false
				if !s.actionStep(job, children[:n], ids) {
					return false
				}
				children = children[n:]
			}
			return true
		}
		return false
	})
	return valid && steps
}

func (s *snapshot) actionStep(job string, lines []actionLine, ids map[string]bool) bool {
	var p pin
	var id string
	var run, shell, with bool
	valid := actionFields(lines, 8, func(f actionLine, children []actionLine) bool {
		switch f.key {
		case "id":
			id = strings.ToLower(f.value)
			return actionID.MatchString(f.value) && !ids[id]
		case "uses":
			var ok bool
			p, ok = actionPin(f.value)
			return ok
		case "run":
			run = true
		case "shell", "working-directory":
			shell = true
		case "with", "env":
			with = with || f.key == "with"
			return actionSettings(f, children)
		case "name", "if", "timeout-minutes", "continue-on-error":
		default:
			return false
		}
		return f.value != ""
	})
	isAction := p.name != ""
	if !valid || run == isAction || run && with || isAction && shell {
		return false
	}
	if id != "" {
		ids[id] = true
	}
	// Matching by position would report false updates on a reorder. The
	// package is always part of the key, even with an explicit step ID.
	return run || s.add("uses", job+"/"+id+"/"+p.name, p)
}
