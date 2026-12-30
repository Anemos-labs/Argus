package review

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// Screen the exact prompt sent for a change. A key-like name can be a
// declaration or a read from another object. Recognize those only on a
// complete numbered addition, bound to the same path and Git HEAD bytes.
// Prose, headers, deleted lines and optional source retain the strict rule.
// Numeric locations are local diagnostics. No matched text is retained.
func screenChange(d changes.Diff) (withhold bool, headLine int) {
	if !sensitive.MatchString(d.Context) {
		return false, 0
	}
	if !d.InventoryComplete || d.Partial || d.Truncated || len(d.Files) == 0 {
		return true, 0
	}
	// Check the entire original context for provider-specific formats and
	// opaque credential patterns. A source expression never exempts these.
	if sensitive.prefixed.MatchString(d.Context) || sensitive.long.MatchString(d.Context) {
		return true, 0
	}
	hits := sensitive.assignment.FindAllStringIndex(d.Context, -1)
	offset, next, fileIndex := 0, 0, -1
	var file string
	for row := range strings.Lines(d.Context) {
		start := offset
		offset += len(row)
		if strings.HasPrefix(row, "--- ") {
			fileIndex++
			file = ""
		}
		if strings.HasPrefix(row, "+++ b/") && fileIndex >= 0 && fileIndex < len(d.Files) {
			f := d.Files[fileIndex]
			if row == "+++ b/"+f.Path+"\n" && !f.Deleted && !f.Gitlink {
				file = f.Path
			}
		}
		if next >= len(hits) || hits[next][0] >= offset {
			continue
		}
		hit := hits[next]
		next++
		n, source := addedSource(d, file, row)
		if n == 0 || hit[0] < start || hit[1] > offset || next < len(hits) && hits[next][0] < offset ||
			!referenceStatement(file, source) {
			return true, n
		}
	}
	return next != len(hits), 0
}

func addedSource(d changes.Diff, file, row string) (int, string) {
	if file == "" || !strings.HasPrefix(row, "+") || !strings.HasSuffix(row, "\n") {
		return 0, ""
	}
	raw, source, ok := strings.Cut(row[1:len(row)-1], "|")
	n, err := strconv.Atoi(raw)
	if !ok || err != nil || n <= 0 || strconv.Itoa(n) != raw {
		return 0, ""
	}
	quote, ok := d.Quote(file, n)
	if !ok || quote != source {
		return 0, ""
	}
	return n, strings.Trim(source, " \t")
}

const sourceIdentifier = `[a-zA-Z_][a-zA-Z_0-9]{0,63}`

var (
	typedLocal       = regexp.MustCompile(`^(let|var)[ \t]+` + sourceIdentifier + `[ \t]*:[ \t]*(string|number|boolean|unknown)[ \t]*;$`)
	assignmentTarget = regexp.MustCompile(`^(?:(const|let|var)[ \t]+)?((?:` + sourceIdentifier + `\.)*` + sourceIdentifier + `)[ \t]*=[ \t]*(.+)$`)
	projectedField   = regexp.MustCompile(`^` + sourceIdentifier + `(?:\.` + sourceIdentifier + `)+$`)
)

// The fixed HTTP scheme is public. Only recognize a whole JS/TS headers
// property that appends one conventional variable. No arbitrary identifier,
// credential literal, second header, template, call or comment can match.
var bearerReference = regexp.MustCompile(`^headers[ \t]*:[ \t]*\{[ \t]*(?:Authorization|authorization)[ \t]*:[ \t]*` +
	`(?:"Bearer "|'Bearer ')[ \t]*\+[ \t]*` +
	`(?:token|auth|bearer|session|key|password|jwt|credential|secret|accessToken|apiKey|authToken|accessKey|sessionToken|idToken|bearerToken)` +
	`[ \t]*,?[ \t]*\}[ \t]*,?$`)

// Accept whole statements in a deliberately small language. Assignment
// targets must read the same named field, or clear it with a null value.
// In particular a bare word on the right is ambiguous and stays private.
func referenceStatement(file, source string) bool {
	if len(source) > 512 {
		return false
	}
	goSource := false
	switch path.Ext(file) {
	case ".ts", ".tsx", ".mts", ".cts":
		if typedLocal.MatchString(source) {
			return true
		}
	case ".js", ".jsx", ".mjs", ".cjs":
	case ".go":
		goSource = true
	default:
		return false
	}
	if !goSource && bearerReference.MatchString(source) {
		return true
	}
	match := assignmentTarget.FindStringSubmatch(source)
	if match == nil || goSource && match[1] != "" || match[1] != "" && strings.Contains(match[2], ".") {
		return false
	}
	field := match[2][strings.LastIndexByte(match[2], '.')+1:]
	expr := match[3]
	if goSource {
		return expr == "nil" || projectedField.MatchString(expr) && strings.HasSuffix(expr, "."+field)
	}
	expr, ok := strings.CutSuffix(expr, ";")
	if !ok {
		return false
	}
	expr = strings.TrimSpace(expr)
	if expr == "null" || expr == "undefined" {
		return true
	}
	base, ok := strings.CutSuffix(expr, "."+field)
	if !ok {
		return false
	}
	r := readExpression{rest: base}
	return r.value(0) && r.rest == ""
}

// Only named values, member access, calls, grouping and await can occur
// before a property projection. No arbitrary string argument, template,
// comment, index, operator, extra statement or nested assignment is eligible.
type readExpression struct{ rest string }

var readName = regexp.MustCompile(`^` + sourceIdentifier)

// A closed set of conventional enum options can accompany helper calls.
// Anything else in an object literal, including a second key, fails closed.
var enumArgument = regexp.MustCompile(`^\{[ \t]*role[ \t]*:[ \t]*(?:"(?:owner|admin|member|user|guest)"|'(?:owner|admin|member|user|guest)')[ \t]*\}`)

func (r *readExpression) take(prefix string) bool {
	tail, ok := strings.CutPrefix(r.rest, prefix)
	if ok {
		r.rest = strings.TrimLeft(tail, " \t")
	}
	return ok
}
func (r *readExpression) name() bool {
	s := readName.FindString(r.rest)
	return s != "" && r.take(s)
}
func (r *readExpression) value(depth int) bool {
	if depth >= 12 {
		return false
	}
	if !r.take("await ") {
		r.take("await\t")
	}
	if r.take("(") {
		if !r.value(depth+1) || !r.take(")") {
			return false
		}
	} else if !r.name() {
		return false
	}
	for {
		switch {
		case r.take("."):
			if !r.name() {
				return false
			}
		case r.take("("):
			if r.take(")") {
				continue
			}
			for {
				if opt := enumArgument.FindString(r.rest); opt != "" {
					r.take(opt)
				} else if !r.value(depth + 1) {
					return false
				}
				if r.take(")") {
					break
				}
				if !r.take(",") {
					return false
				}
			}
		default:
			return true
		}
	}
}
