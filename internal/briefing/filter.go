package briefing

import (
	"bytes"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPath = 320

var docNames = []string{
	"REQUIREMENTS.md", "requirements.md", "Requirements.md", "README.md", "readme.md",
	"README.rst", "README.txt", "README", "SPEC.md", "spec.md", "CONTRACT.md", "contract.md",
	"REQUIREMENTS.txt", "requirements.txt",
}

func documentation(name string) bool {
	for _, doc := range docNames {
		if strings.EqualFold(name, doc) {
			return true
		}
	}
	return false
}

// Keep the default scope small and explicit. In particular, answer keys,
// fixture metadata, local settings, keys and logs must never be candidates.
var blockedName = regexp.MustCompile(`(?i)(?:^|[./_ -])(?:benchmarks?|fixtures?|testdata|datasets?|labels?|goldens?|oracles?|answers?(?:key)?|solutions?|expected(?:output)?|ground[_ -]?truth|grading|evaluations?|scorers?|judges?|transcripts?|sessions?|logs?|secrets?|creds?|credentials?|private|personal|passwords?|passwd|passphrases?|tokens?|api[_ -]?keys?|keys?|certs?|keystore|vault|chatgpt|sleipnir|vendor|node_modules|dist|build|generated|coverage|snapshots?|__pycache__)(?:$|[./_ -])`)

func safePath(s string) bool {
	return sourcePath(s, false)
}

// SourceCandidate applies the same path exclusions as the live evidence
// library. Callers still need to check project-specific exclusions.
func SourceCandidate(name string) bool { return sourcePath(name, true) }

// TaskPath checks the name alone. Only allow a hidden directory for a
// workflow name. The check does not authorize reading a file.
func TaskPath(s string) bool {
	if strings.HasPrefix(s, ".github/workflows/") && (strings.HasSuffix(s, ".yml") || strings.HasSuffix(s, ".yaml")) {
		return len(s) <= maxPath && referencePath(s[1:])
	}
	return referencePath(s)
}

func referencePath(s string) bool {
	// Allow the conventional Gradle filename. Still reject build
	// directories and every other reserved path component.
	screen := s
	switch strings.ToLower(path.Base(s)) {
	case "build.gradle", "build.gradle.kts":
		screen, _ = path.Split(s)
	}
	if len(s) > maxPath || !fs.ValidPath(s) || strings.ContainsAny(s, "\\:*?[]") ||
		strings.TrimSpace(s) != s || blockedName.MatchString(screen) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	for segment := range strings.SplitSeq(s, "/") {
		if strings.HasPrefix(segment, ".") || strings.HasPrefix(segment, "-") || privateText([]byte(segment)) {
			return false
		}
	}
	return true
}

// Live reviews also consider project documentation and interface source.
// Standalone assessments retain their versioned file selection.
func sourcePath(s string, live bool) bool {
	if !referencePath(s) {
		return live && strings.HasPrefix(s, ".github/workflows/") && TaskPath(s)
	}
	if documentation(path.Base(s)) {
		return true
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, ".min.") || strings.HasSuffix(lower, ".pb.go") {
		return false
	}
	if live && projectSource(lower) {
		return true
	}
	switch path.Ext(lower) {
	case ".md", ".mdx", ".rst", ".adoc", ".css", ".scss", ".less", ".html", ".htm", ".astro", ".xml", ".clj", ".fs", ".r", ".jl", ".hs", ".kts", ".groovy", ".m", ".mm":
		return live
	case ".go", ".py", ".pyi", ".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs",
		".c", ".cc", ".cpp", ".h", ".hpp", ".rs", ".rb", ".java", ".kt", ".cs", ".php", ".swift",
		".scala", ".dart", ".lua", ".ex", ".exs", ".sql", ".sh", ".vue", ".svelte", ".zig":
		return true
	}
	return false
}

// Include interfaces, templates, build files and additional programming
// languages. Don't use a generic JSON, YAML, text or extensionless file
// as evidence. Those formats frequently contain stored data and settings.
func projectSource(lower string) bool {
	switch path.Base(lower) {
	case "makefile", "gnumakefile", "dockerfile", "containerfile", "cmakelists.txt", "justfile", "rakefile", "gemfile",
		"package.json", "tsconfig.json", "jsconfig.json", "deno.json", "go.mod", "go.work", "cargo.toml", "pyproject.toml",
		"requirements.txt", "composer.json", "build.gradle", "settings.gradle", "mix.exs", "pubspec.yaml",
		"openapi.yaml", "openapi.yml", "openapi.json", "swagger.yaml", "swagger.yml", "swagger.json":
		return true
	}
	if strings.HasSuffix(lower, ".schema.json") || apiSpec(lower) {
		return true
	}
	switch path.Ext(lower) {
	case ".phpt":
		return true
	case ".graphql", ".graphqls", ".gql", ".proto", ".prisma", ".thrift", ".avsc", ".capnp", ".fbs", ".wit", ".xsd",
		".hxx", ".cxx", ".hh", ".inl", ".ipp", ".cu", ".cuh", ".cljc", ".cljs", ".fsharp", ".fsx",
		".ml", ".mli", ".elm", ".erl", ".hrl", ".eex", ".heex", ".hx", ".nim", ".cr", ".v", ".vhd", ".sv",
		".gleam", ".pas", ".vb", ".vbs", ".cl", ".cob", ".lisp", ".scm", ".rkt", ".pl", ".pm", ".tcl",
		".ps1", ".psm1", ".bash", ".zsh", ".fish", ".awk", ".mk", ".cmake", ".gradle", ".bazel", ".bzl", ".nix",
		".csproj", ".fsproj", ".razor", ".cshtml", ".swiftinterface", ".sol", ".tf", ".hcl", ".dockerfile",
		".sass", ".styl", ".pcss", ".erb", ".twig", ".jinja", ".jinja2", ".j2", ".mustache", ".hbs", ".handlebars",
		".pug", ".ejs", ".gohtml", ".liquid", ".mdoc", ".feature", ".asciidoc":
		return true
	}
	return false
}

// Multi-document API descriptions often put each route in its own
// YAML file. Keep generic JSON, lock files and unrelated YAML out.
func apiSpec(lower string) bool {
	ext := path.Ext(lower)
	if ext != ".yaml" && ext != ".yml" && ext != ".json" {
		return false
	}
	stem := strings.TrimSuffix(lower, ext)
	if strings.HasSuffix(stem, ".openapi") || strings.HasSuffix(stem, ".swagger") {
		return true
	}
	if ext == ".json" || strings.HasSuffix(stem, "-lock") || strings.HasSuffix(stem, ".lock") {
		return false
	}
	for dir := range strings.SplitSeq(path.Dir(lower), "/") {
		if dir == "openapi" || dir == "swagger" {
			return true
		}
	}
	return false
}

// Each alternative starts with a fixed word. Build the search hints and
// the case-insensitive pattern together so a new rule cannot bypass the
// whole-file check. The original expressions also handle row masking.
var (
	fields = []string{"authorization", "cookie", "api[ _-]?key", "private[ _-]?key", "access[ _-]?key", "secret[ _-]?key",
		"token", "secret", "passwd", "password", "passphrase", "credential", "client[_ -]?id"}
	fieldName  = "(?:" + strings.Join(fields, "|") + `)["']?`
	assignment = prefixed(fields, `["']?\s*(?::=|:|=)\s*[^=\s]`)
	credential = prefixed([]string{
		`-----BEGIN [^-\n]{0,80}(?:KEY|CERTIFICATE)`, `github_pat_`, `xox[baprs]-`, `sk_(?:live|test)_`, `gh[opusr]_[a-z0-9]{8,}`,
		`sk-[a-z0-9_-]{12,}`, `bearer\s+[a-z0-9+/_.=-]{12,}`, `basic\s+[a-z0-9+/_.=-]{12,}`,
		`eyJ[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]+`, `akia[a-z0-9]{16}`, `asia[a-z0-9]{16}`,
	}, "")
	privateAddress = regexp.MustCompile(`(?i)(?:[a-z0-9_.+-]+@[a-z0-9.-]+\.[a-z]{2,}|://[^/\s]{1,200}@|://(?:localhost|127\.|10\.|192\.168\.|172\.(?:1[6-9]|2[0-9]|3[01])\.)|/(?:home|users)/[^/\s]+/)`)
)

func opaqueValue(b []byte) bool {
	// Opaque alphanumeric runs can carry credentials even without a known
	// provider prefix. Reject mixed letter/digit runs conservatively.
	var n int
	var digit, letter bool
	for _, c := range b {
		switch {
		case 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
			letter = true
		case '0' <= c && c <= '9':
			digit = true
		case c == '-' || c == '_' || c == '+' || c == '/':
		default:
			n, digit, letter = 0, false, false
			continue
		}
		n++
		if n >= 32 && digit && letter {
			return true
		}
	}
	return false
}

type prefixedRE struct {
	*regexp.Regexp
	at     *regexp.Regexp
	starts []string
}

func prefixed(opts []string, suffix string) prefixedRE {
	expr := "(?i)(?:" + strings.Join(opts, "|") + ")" + suffix
	test := prefixedRE{Regexp: regexp.MustCompile(expr), at: regexp.MustCompile("^(?:" + expr + ")")}
	for _, opt := range opts {
		start, _ := regexp.MustCompile(opt).LiteralPrefix()
		if start == "" || !asciiWord(start) {
			test.starts = nil
			break
		}
		test.starts = append(test.starts, strings.ToLower(start))
	}
	return test
}

func asciiWord(s string) bool {
	for _, c := range s {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Check the original bytes at every possible start, including overlaps.
// Very dense matches switch back to the ordinary linear scan.
func (p prefixedRE) visit(lower []byte, check func(int) bool) bool {
	if len(p.starts) == 0 || lower == nil {
		return false
	}
	checks := 0
	for _, start := range p.starts {
		for pos := 0; pos < len(lower); pos++ {
			i := bytes.Index(lower[pos:], []byte(start))
			if i < 0 {
				break
			}
			pos += i
			if checks >= 256+len(lower)/64 {
				return false
			}
			checks++
			if !check(pos) {
				return true
			}
		}
	}
	return true
}

func (p prefixedRE) match(b, lower []byte) bool {
	found := false
	if !p.visit(lower, func(pos int) bool {
		found = p.at.Match(b[pos:])
		return !found
	}) {
		return p.Match(b)
	}
	return found
}

// Masking needs successive, non-overlapping matches. Check starts in
// byte order and skip any consumed by the preceding match. No option
// accepts an empty string or depends on preceding characters.
func (p prefixedRE) hits(b, lower []byte, n int) [][]int {
	var starts []int
	if !p.visit(lower, func(pos int) bool {
		starts = append(starts, pos)
		return len(starts) < 2048
	}) || len(starts) >= 2048 {
		return p.FindAllIndex(b, n)
	}
	slices.Sort(starts)
	var hits [][]int
	end := 0
	for _, pos := range starts {
		if pos < end {
			continue
		}
		if len(hits) == n {
			break
		}
		if hit := p.at.FindIndex(b[pos:]); hit != nil {
			hit[0] += pos
			hit[1] += pos
			end = hit[1]
			hits = append(hits, hit)
		}
	}
	return hits
}

// Keep indexes aligned to the original even in multilingual source. If a
// non-ASCII character folds to an ASCII letter (such as the Kelvin sign),
// run the full case-insensitive matcher instead.
func asciiLower(b []byte) []byte {
	lower := bytes.Clone(b)
	for i := 0; i < len(b); {
		c := b[i]
		if c < utf8.RuneSelf {
			if c >= 'A' && c <= 'Z' {
				lower[i] = c + ('a' - 'A')
			}
			i++
			continue
		}
		r, w := utf8.DecodeRune(b[i:])
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < utf8.RuneSelf {
				return nil
			}
		}
		i += w
	}
	return lower
}

// Most addresses in source are ordinary links or annotations.
// A mail address must have at least one matching character directly
// before @. The other formats start at a scheme delimiter or a slash.
var addressAt = regexp.MustCompile("^(?:" + privateAddress.String() + ")")

func address(b, lower []byte) bool {
	if lower == nil {
		return privateAddress.Match(b)
	}
	for _, term := range []string{"@", "://", "/home/", "/users/"} {
		for i := 0; i < len(b); i++ {
			next := bytes.Index(lower[i:], []byte(term))
			if next < 0 {
				break
			}
			i += next
			start := i
			if term == "@" {
				start--
			}
			if start >= 0 && addressAt.Match(b[start:]) {
				return true
			}
		}
	}
	return false
}

func privateText(b []byte) bool {
	if opaqueValue(b) {
		return true
	}
	lower := asciiLower(b)
	if bytes.ContainsAny(b, ":=") && assignment.match(b, lower) {
		return true
	}
	if address(b, lower) {
		return true
	}
	return credential.match(b, lower)
}

// SafeContextText screens a whole fragment before it is combined with
// source. This does not establish the origin or authority of the text.
func SafeContextText(s string) bool { return safeText([]byte(s)) }

// Check the entire bounded blob before clipping. A secret on a later line
// excludes the whole file. This filter deliberately favors omissions.
func safeText(b []byte) bool {
	return printableText(b) && !privateText(b)
}

func printableText(b []byte) bool {
	if len(bytes.TrimSpace(b)) == 0 || !utf8.Valid(b) {
		return false
	}
	for i := 0; i < len(b); {
		if b[i] >= ' ' && b[i] < 0x7f || b[i] == '\t' || b[i] == '\n' {
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		if r != '\n' && r != '\t' && !(r == '\r' && i+1 < len(b) && b[i+1] == '\n') && !unicode.IsPrint(r) {
			return false
		}
		i += n
	}
	return true
}
