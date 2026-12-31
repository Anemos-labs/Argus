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
// workflow name. This does not expand the evidence library's file types
// or authorize reading a file.
func TaskPath(s string) bool {
	if strings.HasPrefix(s, ".github/workflows/") && (strings.HasSuffix(s, ".yml") || strings.HasSuffix(s, ".yaml")) {
		return len(s) <= maxPath && referencePath(s[1:])
	}
	return referencePath(s)
}

func referencePath(s string) bool {
	if len(s) > maxPath || !fs.ValidPath(s) || strings.ContainsAny(s, "\\:*?[]") ||
		strings.TrimSpace(s) != s || blockedName.MatchString(s) {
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
		return false
	}
	if documentation(path.Base(s)) {
		return true
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, ".min.") || strings.HasSuffix(lower, ".pb.go") {
		return false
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

var (
	assignment     = regexp.MustCompile(`(?i)(?:authorization|cookie|(?:api|private|access|secret)[ _-]?key|token|secret|passwd|password|passphrase|credential|client[_ -]?id)["']?\s*(?::=|:|=)\s*[^=\s]`)
	credential     = regexp.MustCompile(`(?i)(?:-----BEGIN [^-\n]{0,80}(?:KEY|CERTIFICATE)|github_pat_|xox[baprs]-|sk_(?:live|test)_|gh[opusr]_[a-z0-9]{8,}|sk-[a-z0-9_-]{12,}|(?:bearer|basic)\s+[a-z0-9+/_.=-]{12,}|eyJ[a-z0-9_-]{8,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]+|(?:akia|asia)[a-z0-9]{16})`)
	privateAddress = regexp.MustCompile(`(?i)(?:[a-z0-9_.+-]+@[a-z0-9.-]+\.[a-z]{2,}|://[^/\s]{1,200}@|://(?:localhost|127\.|10\.|192\.168\.|172\.(?:1[6-9]|2[0-9]|3[01])\.)|/(?:home|users)/[^/\s]+/)`)
)

func privateText(b []byte) bool {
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
	return !privateText(b)
}
