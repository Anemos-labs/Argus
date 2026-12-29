package supply

import (
	"regexp"
	"strings"
)

var (
	goDirective = regexp.MustCompile(`^` + number + `\.` + number + `(\.` + number + `)?$`)
	modulePath  = regexp.MustCompile(`^[a-zA-Z0-9_~.-]+(/[a-zA-Z0-9_~.-]+)*$`)
)

func (s *snapshot) parseGo(file string, data []byte) bool {
	block, goLine, toolchain := false, false, false
	module := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		if len(line) > 8192 || strings.ContainsRune(line, 0) {
			return false
		}
		line = strings.TrimSuffix(line, "\r")
		if file == "go.mod" {
			prefix, _, comment := strings.Cut(line, "//")
			if comment && prefix != "" && !strings.HasSuffix(prefix, " ") && !strings.HasSuffix(prefix, "\t") {
				return false
			}
			line = prefix
		}
		if strings.Trim(line, " \t") == "" {
			continue
		}
		for _, c := range line {
			if c != '\t' && (c < ' ' || c > '~') {
				return false
			}
		}
		fields := strings.Fields(line)
		if file == "go.sum" {
			if !s.sum(fields) {
				return false
			}
			continue
		}
		if block {
			if len(fields) == 1 && fields[0] == ")" {
				block = false
			} else if !s.require(fields) {
				return false
			}
			continue
		}
		if len(fields) < 2 {
			return false
		}
		switch fields[0] {
		case "module":
			if module != "" || len(fields) != 2 || !validModulePath(fields[1]) {
				return false
			}
			module = fields[1]
		case "go":
			if goLine || len(fields) != 2 || !goDirective.MatchString(fields[1]) {
				return false
			}
			goLine = true
		case "toolchain":
			version, ok := strings.CutPrefix(fields[1], "go")
			if toolchain || len(fields) != 2 || fields[1] != "default" && (!ok || !goDirective.MatchString(version)) {
				return false
			}
			toolchain = true
		case "require":
			if len(fields) == 2 && fields[1] == "(" {
				block = true
			} else if !s.require(fields[1:]) {
				return false
			}
		default:
			// Includes source replacements. Do not report a require diff
			// when other directives may change its interpretation.
			return false
		}
	}
	_, self := s.pins[identity{"require", module}]
	return file == "go.sum" || module != "" && !block && !self
}

func validModulePath(name string) bool {
	if len(name) > 512 || !modulePath.MatchString(name) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "." || part == ".." || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func (s *snapshot) require(fields []string) bool {
	if len(fields) != 2 || !validModulePath(fields[0]) || !goVersion.MatchString(fields[1]) {
		return false
	}
	p := pin{}
	if goName(fields[0]) {
		p.name, p.version = fields[0], fields[1]
	}
	return s.add("require", fields[0], p)
}

func (s *snapshot) sum(fields []string) bool {
	if len(fields) != 3 || !validModulePath(fields[0]) {
		return false
	}
	version, modFile := strings.CutSuffix(fields[1], "/go.mod")
	hash, ok := strings.CutPrefix(fields[2], "h1:")
	if !ok || !digestOK(hash, 32) || !goVersion.MatchString(version) {
		return false
	}
	section := "archive"
	if modFile {
		section = "go.mod"
	}
	p := pin{}
	if goName(fields[0]) {
		p.name, p.version, p.checksum = fields[0], version, hash
	}
	// A module can have many recorded versions. Keep additions and removals
	// separate, since a go.sum record does not select a dependency version.
	return s.add(section, fields[0]+" "+version, p)
}
