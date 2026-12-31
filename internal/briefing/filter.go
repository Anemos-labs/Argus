package briefing

import (
	"bytes"
	"io/fs"
	"path"
	"regexp"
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

const fieldName = `(?:authorization|cookie|(?:api|private|access|secret)[ _-]?key|token|secret|passwd|password|passphrase|credential|client[_ -]?id)["']?`

var (
	assignment     = regexp.MustCompile(`(?i)` + fieldName + `\s*(?::=|:|=)\s*[^=\s]`)
	credential     = regexp.MustCompile(`(?i)(?:-----BEGIN [^-\n]{0,80}(?:KEY|CERTIFICATE)|github_pat_|xox[baprs]-|sk_(?:live|test)_|gh[opusr]_[a-z0-9]{8,}|sk-[a-z0-9_-]{12,}|(?:bearer|basic)\s+[a-z0-9+/_.=-]{12,}|eyJ[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]+|(?:akia|asia)[a-z0-9]{16})`)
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

func privateText(b []byte) bool {
	if opaqueValue(b) {
		return true
	}
	// Most source has punctuation but no credential terms. Cheap literal
	// prechecks avoid a case-insensitive regex pass over every large file.
	lower := bytes.ToLower(b)
	has := func(words ...string) bool {
		for _, word := range words {
			if bytes.Contains(lower, []byte(word)) {
				return true
			}
		}
		return false
	}
	if bytes.ContainsAny(b, ":=") && has("authorization", "cookie", "key", "token", "secret", "passwd", "password", "passphrase", "credential", "client") && assignment.Match(b) {
		return true
	}
	if has("@", "://", "/home/", "/users/") && privateAddress.Match(b) {
		return true
	}
	return len(b) >= 8 && has("-----begin", "github_pat_", "xox", "sk_", "gh", "sk-", "bearer", "basic", "eyj", "akia", "asia") && credential.Match(b)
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
		r, n := utf8.DecodeRune(b[i:])
		if r != '\n' && r != '\t' && !(r == '\r' && i+1 < len(b) && b[i+1] == '\n') && !unicode.IsPrint(r) {
			return false
		}
		i += n
	}
	return true
}
