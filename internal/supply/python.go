package supply

import (
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Follow the requirements/constraints variants in policy.supplyFile. Never
// return an environment name, directory or user-supplied filename variant.
func pythonFilename(name, base string) string {
	ext := path.Ext(base)
	switch ext {
	case ".txt", ".in", ".pip":
	default:
		return ""
	}
	stem := strings.TrimSuffix(base, ext)
	for _, kind := range []string{"requirements", "constraints"} {
		if rest, ok := strings.CutPrefix(stem, kind); ok && (rest == "" || strings.IndexAny(rest, ".-_") == 0) {
			return kind + ext
		}
	}
	if strings.HasSuffix(stem, "-requirements") || strings.HasSuffix(stem, "_requirements") {
		return "requirements" + ext
	}
	kind := ""
	for dir := range strings.SplitSeq(path.Dir(name), "/") {
		switch strings.ToLower(dir) {
		case "requirements":
			kind = "requirements"
		case "constraints":
			kind = "constraints"
		}
	}
	if kind == "" {
		return ""
	}
	return kind + ext
}

var (
	pythonName       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*`)
	pythonSeparators = regexp.MustCompile(`[_.-]+`)
	pythonVersion    = regexp.MustCompile(`^` + number + `(\.` + number + `){0,3}((a|b|rc|\.dev|\.post)` + number + `)?$`)
	pythonHash       = regexp.MustCompile(`^hash=sha256:[a-fA-F0-9]{64}$`)
	pythonEncoding   = regexp.MustCompile(`coding[:=]`)
)

func (s *snapshot) parsePython(section string, data []byte) bool {
	for line := range strings.SplitSeq(string(data), "\n") {
		if len(line) > 8192 {
			return false
		}
		line = strings.TrimSuffix(line, "\r")
		for _, c := range line {
			if c != '\t' && !unicode.IsPrint(c) {
				return false
			}
		}
		line = strings.Trim(line, " \t")
		// A continuation can consume a seemingly independent declaration.
		// Never interpret its next physical line on its own.
		if strings.HasSuffix(line, "\\") {
			return false
		}
		if prefix, comment, found := strings.Cut(line, "#"); found {
			if prefix == "" && pythonEncoding.MatchString(comment) || prefix != "" && !pythonSpaceSuffix(prefix) {
				return false
			}
			line = strings.TrimRight(prefix, " \t")
		}
		if line == "" {
			continue
		}
		if !s.pythonLine(section, line) {
			return false
		}
	}
	return true
}

func pythonSpaceSuffix(s string) bool {
	return strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t")
}

// Apply the shared display guard to both separator spellings so alternate
// spellings cannot turn filtered names into visible labels.
func pythonDisplayName(name, key string) bool {
	if strings.Contains(name, ".") || !component(name) || name != key && !component(key) {
		return false
	}
	return !strings.Contains(key, "-") || component(strings.ReplaceAll(key, "-", "_"))
}

func (s *snapshot) pythonLine(section, line string) bool {
	name := pythonName.FindString(line)
	if name == "" || len(name) > 256 || strings.ContainsAny(name[len(name)-1:], "._-") {
		return false
	}
	spec := strings.TrimLeft(line[len(name):], " \t")
	// Only a single inline digest has local, supported meaning. An include,
	// source option or unidentifiable path can affect unrelated declarations.
	spec, option, hasHash := strings.Cut(spec, "--")
	if hasHash && (!pythonSpaceSuffix(spec) || !pythonHash.MatchString(option)) {
		return false
	}
	spec = strings.TrimRight(spec, " \t")
	if strings.ContainsAny(spec, "/\\@$:") || strings.Contains(spec, " -") || strings.Contains(spec, "\t-") ||
		spec == "" && strings.Contains(name, ".") || spec != "" && strings.IndexAny(spec, "=~<>![;") != 0 {
		return false
	}
	version, exact := strings.CutPrefix(spec, "==")
	version = strings.TrimLeft(version, " \t")
	if exact {
		// Never split an ambiguous physical line into separate packages.
		first, _, _ := strings.Cut(version, ";")
		first, _, _ = strings.Cut(first, ",")
		first = strings.TrimRight(first, " \t")
		if first == "" || strings.ContainsAny(first, " \t") {
			return false
		}
	} else if strings.HasPrefix(spec, "=") {
		return false
	}
	// Normalize aliases for matching even if the display grammar excludes
	// one spelling. A range, marker, extra or hidden name must never turn
	// its matching exact pin on the other side into an addition or removal.
	key := strings.ToLower(name)
	if strings.ContainsAny(key, "._") || strings.Contains(key, "--") {
		key = pythonSeparators.ReplaceAllString(key, "-")
	}
	var p pin
	if exact && pythonVersion.MatchString(version) && pythonDisplayName(name, key) {
		p = pin{name: key, version: version, checksum: strings.ToLower(option)}
	}
	return s.add(section, key, p)
}
