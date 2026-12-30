package codemap

import (
	"html"
	"path"
	"slices"
	"strings"
)

const exactAsset = "asset"

func webFile(name string) bool {
	switch path.Ext(name) {
	case ".html", ".htm", ".css", ".vue", ".svelte":
		return true
	}
	return false
}

func relativeImport(spec string) bool {
	return strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// Keep only literal paths. A browser URL is relative to its containing
// file, never a TypeScript alias, package name or generated .js fallback.
func (f *file) asset(raw, kind string) {
	spec, _, _ := strings.Cut(strings.TrimSpace(raw), "?")
	spec, _, _ = strings.Cut(spec, "#")
	if spec == "" || strings.HasPrefix(spec, "/") || strings.ContainsAny(spec, "\\:<>%\x00\r\n{}$") {
		return
	}
	switch kind {
	case "script":
		switch parserKind(spec) {
		case "TypeScript", "JavaScript":
		default:
			return
		}
	case "style":
		if parserKind(spec) != "CSS" {
			return
		}
	case "template":
		if parserKind(spec) != "HTML" {
			return
		}
	}
	if !relativeImport(spec) {
		spec = "./" + spec
	}
	f.addImport(spec, exactAsset)
}

const markupSpace = " \t\r\n\f"

// Consume a complete tag, including quotes on unrelated attributes. Never
// reinterpret an attribute's value as another tag or a second attribute.
func tag(s string) (string, map[string]string, bool, string) {
	stop := strings.IndexAny(s, markupSpace+"/>")
	if stop < 0 {
		return "", nil, false, ""
	}
	name := strings.ToLower(s[:stop])
	var attrs map[string]string
	s = s[stop:]
	for {
		s = strings.TrimLeft(s, markupSpace)
		switch {
		case len(s) == 0:
			return "", nil, false, ""
		case s[0] == '>':
			return name, attrs, false, s[1:]
		case strings.HasPrefix(s, "/>"):
			return name, attrs, true, s[2:]
		case s[0] == '/' || s[0] == '=':
			s = s[1:]
			continue
		}
		end := strings.IndexAny(s, markupSpace+"=/>")
		if end < 0 {
			return "", nil, false, ""
		}
		key := strings.ToLower(s[:end])
		s = strings.TrimLeft(s[end:], markupSpace)
		value := ""
		if strings.HasPrefix(s, "=") {
			s = strings.TrimLeft(s[1:], markupSpace)
			if s == "" {
				return "", nil, false, ""
			}
			if s[0] == '"' || s[0] == '\'' {
				var ok bool
				value, s, ok = strings.Cut(s[1:], s[:1])
				if !ok {
					return "", nil, false, ""
				}
			} else {
				end = strings.IndexAny(s, markupSpace+">")
				if end < 0 {
					return "", nil, false, ""
				}
				value, s = s[:end], s[end:]
			}
		}
		switch key {
		case "src", "href", "lang", "type", "rel":
			if attrs == nil {
				attrs = map[string]string{}
			}
			if _, exists := attrs[key]; !exists {
				attrs[key] = html.UnescapeString(value)
			}
		}
	}
}

func rawBlock(s, name string) (body, rest string) {
	for off := 0; ; {
		closeAt := strings.Index(s[off:], "</")
		if closeAt < 0 {
			return s, ""
		}
		at := off + closeAt
		off = at + 2
		end := off + len(name)
		if end >= len(s) || !strings.EqualFold(s[off:end], name) || !strings.ContainsRune(markupSpace+"/>", rune(s[end])) {
			continue
		}
		_, rest, _ = strings.Cut(s[end:], ">")
		return s[:at], rest
	}
}

func (f *file) parseMarkup(kind, s string) {
	var templates int
	for {
		_, next, ok := strings.Cut(s, "<")
		if !ok || next == "" {
			return
		}
		s = next
		if strings.HasPrefix(s, "!--") {
			_, s, _ = strings.Cut(s[3:], "-->")
			continue
		}
		if s[0] == '/' {
			name, _, _, rest := tag(s[1:])
			if name == "template" && templates > 0 {
				templates--
			}
			s = rest
			continue
		}
		if !(s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z' || s[0] == '!' || s[0] == '?') {
			continue
		}
		name, attrs, closed, rest := tag(s)
		s = rest
		var body string
		switch name {
		case "script", "style", "textarea", "title", "xmp", "iframe", "noembed", "noframes":
			if kind == "HTML" || !closed {
				body, s = rawBlock(s, name)
			}
		}
		inert := templates > 0
		if name == "template" && (!closed || kind == "HTML") {
			templates++
		}
		if inert {
			continue
		}
		switch name {
		case "base":
			if _, found := attrs["href"]; kind == "HTML" && found {
				// The document can rebase even links seen before this tag.
				f.Imports = nil
				return
			}
		case "link":
			if slices.Contains(strings.Fields(strings.ToLower(attrs["rel"])), "stylesheet") {
				f.asset(attrs["href"], "style")
			}
		case "style", "script", "template":
			f.markupBlock(kind, name, attrs, body)
		}
	}
}

func (f *file) markupBlock(kind, name string, attrs map[string]string, body string) {
	if name == "template" && kind != "Vue" {
		return
	}
	typ := strings.ToLower(strings.TrimSpace(attrs["type"]))
	switch name {
	case "script":
		switch typ {
		case "", "module", "text/javascript", "application/javascript":
		default:
			return
		}
		switch strings.ToLower(attrs["lang"]) {
		case "", "js", "jsx", "ts", "tsx", "javascript", "typescript":
		default:
			return
		}
	case "style":
		if typ != "" && typ != "text/css" || attrs["lang"] != "" && !strings.EqualFold(attrs["lang"], "css") {
			return
		}
	}
	if src, found := attrs["src"]; found {
		if kind == "Vue" && relativeImport(src) || kind == "HTML" && name == "script" {
			f.asset(src, name)
		}
		return
	}
	if name == "style" {
		f.parseCSS(body)
		return
	}
	if name != "script" || body == "" || kind == "HTML" && typ != "module" {
		return
	}
	first := len(f.Imports)
	f.parseJS([]byte(body))
	f.Test = false // An embedded snippet does not make a page a test runner.
	if kind == "HTML" {
		// Inline modules resolve relative URLs directly in the browser.
		imports := f.Imports[first:]
		f.Imports = f.Imports[:first]
		for _, ref := range imports {
			if relativeImport(ref.Path) {
				f.asset(ref.Path, "script")
			}
		}
	}
}
