package supply

import (
	"encoding/base64"
	"math/bits"
	"regexp"
	"strings"
)

// Admit a deliberately small version grammar. In particular, build strings,
// arbitrary prerelease labels, tags, aliases and local sources are opaque.
const (
	number     = `(0|[1-9][0-9]{0,6})`
	core       = number + `\.` + number + `\.` + number
	prerelease = `(alpha|beta|rc|preview|dev)(\.?` + number + `)?`
	pseudo     = `(0\.)?[0-9]{14}-[0-9a-f]{12}`
)

var (
	npmVersion = regexp.MustCompile(`^` + core + `(-` + prerelease + `)?$`)
	npmSpec    = regexp.MustCompile(`^(>=|<=|[<>~^=])?v?(` + core + `(-` + prerelease + `)?|` + number + `(\.` + number + `)?)$`)
	goVersion  = regexp.MustCompile(`^v` + core + `(-(` + prerelease + `|` + pseudo + `))?(\+incompatible)?$`)
	goPathTag  = regexp.MustCompile(`^v` + number + `$`)
)

func npmName(name string) bool {
	if len(name) > 130 || strings.Contains(name, ".") || name != strings.ToLower(name) {
		return false
	}
	if scope, scoped := strings.CutPrefix(name, "@"); scoped {
		group, pkg, ok := strings.Cut(scope, "/")
		return ok && component(group) && component(pkg)
	}
	return component(name)
}

// A host list limits disclosure of internal hostnames. Membership carries no
// implication about the package, its publisher, or its actual download host.
func goName(name string) bool {
	if len(name) > 160 {
		return false
	}
	host, rest, _ := strings.Cut(name, "/")
	switch host {
	case "example.org", "example.com", "example.net", "example.invalid",
		"github.com", "gitlab.com", "bitbucket.org", "golang.org", "gopkg.in",
		"google.golang.org", "cloud.google.com", "go.opentelemetry.io", "go.uber.org",
		"go.mongodb.org", "go.etcd.io", "k8s.io", "sigs.k8s.io", "gorm.io", "modernc.org":
	default:
		return false
	}
	if strings.Count(rest, "/") > 5 {
		return false
	}
	for part := range strings.SplitSeq(rest, "/") {
		if _, suffix, dotted := strings.Cut(part, "."); dotted && !goPathTag.MatchString(suffix) {
			return false
		}
		if !component(part) {
			return false
		}
	}
	return true
}

// Component length, alphabet and character diversity limits are deliberately
// conservative. Arbitrary repository text never doubles as a display label.
func component(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	lower := strings.ToLower(name)
	if strings.Contains(lower, "github_pat_") {
		return false
	}
	for _, prefix := range []string{"npm_", "sk-", "akia", "xox"} {
		if strings.HasPrefix(lower, prefix) {
			return false
		}
	}
	start, words := 0, 0
	for i := 0; i <= len(name); i++ {
		if i != len(name) && name[i] != '-' && name[i] != '_' && name[i] != '.' {
			continue
		}
		if words >= 6 || !displayWord(name[start:i]) {
			return false
		}
		start, words = i+1, words+1
	}
	return true
}

func displayWord(word string) bool {
	if len(word) == 0 || len(word) > 24 {
		return false
	}
	switch strings.ToLower(word) {
	case "token", "password", "secret", "secrets", "apikey", "credentials", "bearer", "privatekey",
		"ghp", "gho", "ghu", "ghs", "ghr", "glpat",
		"instructions", "prompt", "approve", "execute", "reveal":
		return false
	}
	var chars uint64
	digits := 0
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case 'a' <= c && c <= 'z':
			chars |= 1 << (c - 'a')
		case 'A' <= c && c <= 'Z':
			chars |= 1 << (26 + c - 'A')
		case '0' <= c && c <= '9':
			chars |= 1 << (52 + c - '0')
			digits++
		default:
			return false
		}
	}
	distinct := bits.OnesCount64(chars)
	if digits > 6 || len(word) >= 16 && distinct > 12 {
		return false
	}
	if len(word) >= 12 {
		if distinct*10 >= len(word)*9 || digits >= 2 && distinct >= 8 {
			return false
		}
		if strings.Trim(word, "0123456789abcdefABCDEF") == "" {
			return false
		}
	}
	return true
}

// Compare canonical, well-shaped metadata only. Never hash package content or
// expose the supplied digest. Strict decoding also checks the unused bits.
func digestOK(text string, size int) bool {
	if len(text) != base64.StdEncoding.EncodedLen(size) {
		return false
	}
	// An unpadded 88-character string can decode to 66 bytes.
	var decoded [66]byte
	n, err := base64.StdEncoding.Strict().Decode(decoded[:], []byte(text))
	return err == nil && n == size
}
