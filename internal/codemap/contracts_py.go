package codemap

import (
	"bytes"
	"go/token"
	"slices"
)

// Only compare module-level functions and direct methods of named
// classes. Declared counts are syntactic. Binding, wrappers and dynamic
// signatures can all change how arguments reach a Python function.
func pythonDeclarations(src []byte) declarations {
	f := file{}
	t := jsExpr(f.tokens(src, true))
	if f.Partial {
		return nil
	}
	t = slices.DeleteFunc(t, func(x scriptToken) bool { return !x.literal && x.word == "\n" })
	offsets := token.NewFileSet().AddFile("", -1, len(src))
	offsets.SetLinesForContent(src)
	line := func(x scriptToken) int { return offsets.Line(offsets.Pos(int(x.offset))) }
	out := declarations{}
	owner := ""
	methodIndent := 0
	for i, x := range t {
		if x.literal || (x.word != "def" && x.word != "class") || !t[i+1:].name() {
			continue
		}
		prefix := src[offsets.Offset(offsets.LineStart(line(x))):x.offset]
		indent := len(prefix) - len(bytes.TrimLeft(prefix, " "))
		if rest := bytes.TrimSpace(prefix[indent:]); len(rest) > 0 && string(rest) != "async" || bytes.IndexByte(prefix, '\t') >= 0 {
			return nil
		}
		name := t[i+1].word
		if indent == 0 {
			owner = ""
			methodIndent = 0
			if x.word == "class" {
				owner = name
				continue
			}
		} else {
			if owner == "" || x.word == "class" {
				continue
			}
			if methodIndent == 0 {
				methodIndent = indent
			}
			if indent != methodIndent {
				continue
			}
			name = owner + "." + name
		}
		args, n := t[i+2:].group("(")
		required, defaults := declaration{}, declaration{}
		if n > 0 && (t[i+2+n:].starts(":") || t[i+2+n:].starts("-", ">")) {
			required, defaults = pythonCounts(args, line(x), line)
		}
		out.add(PythonRequired, name, required)
		out.add(PythonDefaults, name, defaults)
	}
	return out
}

// A bare slash or star changes how arguments are passed. Neither adds a
// parameter. *args and **kwargs accept a variable number, so count only
// the named fixed slots. Reject lambda defaults with ambiguous commas.
func pythonCounts(args []jsExpr, start int, line func(scriptToken) int) (declaration, declaration) {
	fixed := declaration{line: start, fields: map[string]int{}}
	opt := declaration{line: start, fields: map[string]int{}}
	for _, p := range args {
		if p.is("/") || p.starts("*") {
			continue
		}
		if !p.name() {
			return declaration{}, declaration{}
		}
		dest := &fixed
		depth := 0
		for _, v := range p[1:] {
			if v.literal {
				continue
			}
			switch v.word {
			case "lambda":
				return declaration{}, declaration{}
			case "[", "{", "(":
				depth++
			case "]", "}", ")":
				depth--
			case "=":
				if depth == 0 {
					dest = &opt
				}
			}
		}
		dest.count++
		dest.fields[p[0].word] = line(p[0])
	}
	return fixed, opt
}
