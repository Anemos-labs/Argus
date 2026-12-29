package supply

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Match the Dockerfile conventions used by the path policy. Only a fixed
// canonical label can reach the result, even for project-specific variants.
func dockerFilename(base string) string {
	if base == "" || len(base) > 4096 || strings.TrimSpace(base) != base || strings.ContainsAny(base, "/\\:") {
		return ""
	}
	for _, r := range base {
		if r < ' ' || r > '~' {
			return ""
		}
	}
	base = strings.ToLower(base)
	switch path.Ext(base) {
	case ".md", ".mdx", ".rst":
		return ""
	case ".dockerfile":
		return "Dockerfile"
	case ".containerfile":
		return "Containerfile"
	}
	for _, canonical := range []string{"Dockerfile", "Containerfile"} {
		if suffix, ok := strings.CutPrefix(base, strings.ToLower(canonical)); ok &&
			(suffix == "" || strings.ContainsRune(".-_", rune(suffix[0]))) {
			return canonical
		}
	}
	return ""
}

var (
	dockerStage    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	dockerPlatform = regexp.MustCompile(`^--platform=[a-z0-9]{1,16}/[a-z0-9]{1,16}(/[a-z0-9]{1,16})?$`)
	dockerHostPart = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	dockerTag      = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
	dockerVersion  = regexp.MustCompile(`^v?` + number + `(\.` + number + `){0,2}(-(` + prerelease +
		`|alpine(` + number + `(\.` + number + `)?)?|slim(-(bookworm|bullseye|trixie))?|bookworm|bullseye|trixie|jammy|noble|focal))?$`)
	dockerSyntax = regexp.MustCompile(`^docker/dockerfile:1(\.[0-9]{1,3}){0,2}$`)
)

// parseDocker inventories literal FROM declarations only. Reject ambiguous
// instruction boundaries so content inside a shell command or a heredoc
// cannot be mistaken for a newly introduced or removed base image.
func (s *snapshot) parseDocker(data []byte) bool {
	if len(data) > MaxInputBytes || !utf8.Valid(data) {
		return false
	}
	aliases := map[string]bool{}
	var pending strings.Builder
	stages := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		const limit = 8192
		if len(line) > limit {
			return false
		}
		line = strings.TrimSuffix(line, "\r")
		for _, r := range line {
			if r != '\t' && (r < ' ' || r > '~') {
				return false
			}
		}
		line = strings.TrimRight(line, " \t")
		if line == "" {
			if pending.Len() > 0 {
				return false
			}
			continue
		}
		if comment, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), "#"); ok {
			key, value, _ := strings.Cut(comment, "=")
			switch strings.ToLower(strings.TrimSpace(key)) {
			case "escape":
				return false
			case "syntax":
				if !dockerSyntax.MatchString(strings.TrimSpace(value)) {
					return false
				}
			}
			continue
		}
		if pending.Len()+len(line) > limit {
			return false
		}
		if prefix, more := strings.CutSuffix(line, "\\"); more {
			if strings.TrimSpace(prefix) == "" || strings.HasSuffix(prefix, "\\") {
				return false
			}
			pending.WriteString(prefix)
			continue
		}
		continued := pending.Len() > 0
		if continued {
			pending.WriteString(line)
			line = pending.String()
			pending.Reset()
		}
		line = strings.TrimLeft(line, " \t")
		i := strings.IndexAny(line, " \t")
		if i <= 0 || strings.Contains(line, "<<") {
			return false
		}
		switch strings.ToUpper(line[:i]) {
		case "FROM":
			stages++
			if continued || stages > maxRecords || !s.dockerFrom(strings.Fields(line[i:]), aliases) {
				return false
			}
		case "ARG":
			// Never expand variables, including defaults.
		case "ADD", "CMD", "COPY", "ENTRYPOINT", "ENV", "EXPOSE", "HEALTHCHECK", "LABEL",
			"MAINTAINER", "RUN", "SHELL", "STOPSIGNAL", "USER", "VOLUME", "WORKDIR":
			if stages == 0 {
				return false
			}
		default:
			return false
		}
	}
	return stages > 0 && pending.Len() == 0
}

func (s *snapshot) dockerFrom(fields []string, aliases map[string]bool) bool {
	if len(fields) > 0 && dockerPlatform.MatchString(fields[0]) {
		fields = fields[1:]
	}
	if len(fields) != 1 && len(fields) != 3 {
		return false
	}
	ref := fields[0]
	local := ref == "scratch" || aliases[strings.ToLower(ref)]
	if len(fields) == 3 {
		alias := strings.ToLower(fields[2])
		if !strings.EqualFold(fields[1], "as") || !dockerStage.MatchString(alias) || aliases[alias] || alias == "scratch" {
			return false
		}
		aliases[alias] = true
	}
	if local {
		return true
	}
	name, p, ok := dockerPin(ref)
	if !ok {
		return false
	}
	// Inventory a repository once. Different pins for the same label
	// cannot be paired safely across stage insertions and reordering.
	if previous, exists := s.pins[identity{"FROM", name}]; exists {
		return previous == p
	}
	return s.add("FROM", name, p)
}

func dockerPin(ref string) (string, pin, bool) {
	if len(ref) > 512 {
		return "", pin{}, false
	}
	base, digest, pinned := strings.Cut(ref, "@")
	if pinned {
		hash, ok := strings.CutPrefix(digest, "sha256:")
		if !ok || len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
			return "", pin{}, false
		}
	}
	registry := ""
	if first, rest, ok := strings.Cut(base, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		registry, base = strings.ToLower(first), rest
		host, port, explicit := strings.Cut(registry, ":")
		if len(host) > 253 {
			return "", pin{}, false
		}
		for part := range strings.SplitSeq(host, ".") {
			if !dockerHostPart.MatchString(part) {
				return "", pin{}, false
			}
		}
		if explicit {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				return "", pin{}, false
			}
		}
	}
	name, tag, tagged := strings.Cut(base, ":")
	if name == "" || len(name) > 160 || name != strings.ToLower(name) || strings.Count(name, "/") > 2 || strings.Contains(name, ".") {
		return "", pin{}, false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !component(part) {
			return "", pin{}, false
		}
	}
	switch {
	case tagged && !dockerTag.MatchString(tag):
		return "", pin{}, false
	case !tagged && pinned:
		tag = "sha256"
	case !dockerVersion.MatchString(tag) && !(pinned && tag == "latest"):
		// Keep an opaque declaration under its known identity. A prior
		// displayable version must not become a spurious removal.
		return name, pin{}, true
	}
	return name, pin{name: name, version: tag, checksum: digest, registry: registry}, true
}
