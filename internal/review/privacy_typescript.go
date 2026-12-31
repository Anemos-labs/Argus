package review

import (
	"regexp"
	"strings"
)

// A function or test can include strings that look like code. Use only
// complete functions and test calls in a new .ts file. Require a clean start and
// end at the same nesting depth. A slash outside a comment or string
// could start a regular expression, so never guess where it ends.
var scriptStart = regexp.MustCompile("^(?:(?:export[ \\t]+)?(?:async[ \\t]+)?function[ \\t]+|(?:test|it|describe|beforeEach|afterEach|beforeAll|afterAll)(?:\\.[a-zA-Z]+)?\\()")

func hideScript(rows []string, hidden []bool) bool {
	type scope struct {
		start, depth int
		matched      bool
	}
	var scopes []scope
	var state scriptState
	ready := true
	for i, line := range rows {
		if ready && (len(state.stack) == 0 || len(scopes) > 0) && !state.block && !state.template && scriptStart.MatchString(strings.TrimLeft(line, " \t")) {
			scopes = append(scopes, scope{start: i, depth: len(state.stack)})
		}
		size := len(scopes)
		floor := 0
		if size > 0 {
			floor = scopes[size-1].depth
		}
		last, ok := state.scan(line, floor)
		if !ok {
			return false
		}
		if sensitive.assignment.MatchString(line) {
			if size == 0 {
				return false
			}
			scopes[size-1].matched = true
		}
		if last != 0 {
			ready = last == '{' || last == ';' || last == '}'
		}
		if size == 0 || len(state.stack) != floor || state.block || state.template {
			continue
		}
		closed := scopes[size-1]
		if last != ';' && !(last == '}' && (closed.start == i || strings.TrimSpace(line) == "}")) {
			return false
		}
		if closed.matched {
			for j := closed.start; j <= i; j++ {
				hidden[j] = true
			}
		}
		scopes = scopes[:size-1]
	}
	return len(scopes) == 0 && len(state.stack) == 0 && !state.block && !state.template
}

// The stack holds delimiters in code. A dollar sign marks a
// substitution inside a template. Its closing brace resumes the literal.
type scriptState struct {
	stack           []byte
	block, template bool
}

func (s *scriptState) scan(line string, floor int) (byte, bool) {
	var last byte
	for j := 0; j < len(line); j++ {
		c := line[j]
		if s.block {
			if strings.HasPrefix(line[j:], "*/") {
				s.block = false
				j++
			}
			continue
		}
		if s.template {
			last = '\x60'
			switch {
			case c == '\x60':
				s.template = false
			case c == '\\':
				j++
				if j == len(line) {
					return 0, false
				}
			case strings.HasPrefix(line[j:], "${"):
				if len(s.stack) >= 256 {
					return 0, false
				}
				s.stack = append(s.stack, '$')
				s.template = false
				j++
			}
			continue
		}
		if c == ' ' || c == '\t' {
			continue
		}
		if strings.HasPrefix(line[j:], "//") {
			break
		}
		if strings.HasPrefix(line[j:], "/*") {
			s.block = true
			j++
			continue
		}
		last = c
		switch c {
		case '/', '\\':
			return 0, false
		case '\x60':
			s.template = true
		case '"', '\'':
			j++
			for j < len(line) && line[j] != c {
				if line[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(line) {
				return 0, false
			}
		case '(', '[', '{':
			s.stack = append(s.stack, c)
		case ')', ']', '}':
			n := len(s.stack)
			if n <= floor {
				return 0, false
			}
			opener := s.stack[n-1]
			s.stack = s.stack[:n-1]
			if opener == '$' && c == '}' {
				s.template = true
			} else if strings.IndexByte("([{", opener) != strings.IndexByte(")]}", c) {
				return 0, false
			}
		}
		if len(s.stack) > 256 {
			return 0, false
		}
	}
	return last, true
}
