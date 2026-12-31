package codemap

import "go/token"

// Use the same lexer that finds local imports. Recognize a deliberately
// small set of top-level declarations. These are test suggestions, never
// type errors, public API guarantees or evidence of a broken caller.
func tsDeclarations(src []byte) declarations { return scriptDeclarations(src, true) }
func jsDeclarations(src []byte) declarations { return scriptDeclarations(src, false) }

func scriptDeclarations(src []byte, typed bool) declarations {
	f := file{}
	t := jsExpr(f.tokens(src, false))
	if f.Partial {
		return nil
	}
	offsets := token.NewFileSet().AddFile("", -1, len(src))
	offsets.SetLinesForContent(src)
	line := func(t scriptToken) int { return offsets.Line(offsets.Pos(int(t.offset))) }
	out := declarations{}
	depth := 0
	for i, x := range t {
		if x.openTemplate {
			return nil
		}
		if x.literal {
			continue
		}
		switch x.word {
		case "(", "[", "{":
			depth++
			continue
		case ")", "]", "}":
			depth--
			if depth < 0 {
				return nil
			}
			continue
		}
		if depth != 0 {
			continue
		}
		if !typed {
			if x.word == "function" || x.word == "const" {
				scriptFunction(out, t[i:], line, false)
			}
		} else if x.word == "export" {
			scriptFunction(out, t[i+1:], line, true)
		} else if x.word == "interface" && t[i+1:].name() {
			// Extends, generics and interface merging need more than
			// one local list of declared properties.
			fields, ok := requiredProperties(t[i+2:], line)
			v := declaration{}
			if ok {
				v = declaration{line: line(x), count: len(fields), fields: fields}
			}
			out.add(TSProperties, t[i+1].word, v)
		}
	}
	if depth != 0 {
		return nil
	}
	return out
}

func scriptFunction(out declarations, t jsExpr, line func(scriptToken) int, typed bool) {
	if t.starts("default") {
		t = t[1:]
	}
	if t.starts("async") {
		t = t[1:]
	}
	if len(t) < 2 || !t[1:].name() {
		return
	}
	name := t[1]
	switch {
	case t.starts("function"):
		t = t[2:]
	case t.starts("const") && t[2:].starts("="):
		t = t[3:]
		if t.starts("async") {
			t = t[1:]
		}
		// Require an arrow, not a factory invocation or parenthesized value.
		_, n := t.group("(")
		if n == 0 || !t[n:].starts("=", ">") {
			return
		}
	default:
		return
	}
	kind := TSParameters
	if !typed {
		kind = JSParameters
	}
	params, n := t.group("(")
	v := declaration{}
	if n > 0 {
		// JS accepts missing and extra arguments. Report only declared
		// named parameters, never a minimum or Function.length.
		count, ok := len(params), true
		if typed {
			count, ok = requiredParameters(params)
		}
		if ok {
			v = declaration{count: count, line: line(name), fields: map[string]int{}}
			for _, param := range params[:count] {
				if !param.name() {
					v = declaration{}
					break
				}
				v.fields[param[0].word] = line(param[0])
			}
		}
	}
	out.add(kind, name.word, v)
}

// The last required slot determines how far an existing call must supply
// arguments, even when an earlier parameter has a default. Decline rest,
// destructuring, "this" parameters and ambiguous generic commas.
func requiredParameters(params []jsExpr) (int, bool) {
	last := 0
	for i, p := range params {
		if !p.name() || p.starts("this") {
			return 0, false
		}
		optional := p[1:].starts("?")
		depth := 0
		for _, v := range p[1:] {
			if v.literal {
				continue
			}
			switch v.word {
			case "<", ">", "void":
				return 0, false
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			case "=":
				if depth == 0 {
					optional = true
				}
			}
		}
		if !optional {
			last = i + 1
		}
	}
	return last, true
}

// Accept simple property signatures with comma, semicolon or newline
// separators. Index signatures, methods and computed keys are ambiguous.
func requiredProperties(t jsExpr, line func(scriptToken) int) (map[string]int, bool) {
	if !t.starts("{") {
		return nil, false
	}
	t = t[1:min(len(t), 513)]
	names := map[string]bool{}
	fields := map[string]int{}
	for len(t) > 0 {
		if t.starts("}") {
			return fields, true
		}
		if t.starts("readonly") && t[1:].name() {
			t = t[1:]
		}
		if !t.name() || names[t[0].word] {
			return nil, false
		}
		key := t[0]
		names[key.word] = true
		t = t[1:]
		if t.starts("?") {
			t = t[1:]
		} else {
			fields[key.word] = line(key)
		}
		if !t.starts(":") {
			return nil, false
		}
		t = t[1:]
		i := 0
		for i < len(t) {
			switch {
			case t[i:].starts("}"), t[i:].starts(","), t[i:].starts(";"):
			case i > 0 && t[i:].name() && line(t[i]) > line(key) && (t[i+1:].starts(":") || t[i+1:].starts("?", ":") || t[i:].starts("readonly") && t[i+1:].name()):
			case t[i:].starts("[", "]"):
				i += 2
				continue
			case t[i].literal, t[i:].name(), t[i:].starts("|"), t[i:].starts("."):
				i++
				continue
			default:
				return nil, false
			}
			break
		}
		if i == 0 {
			return nil, false
		}
		t = t[i:]
		if t.starts(",") || t.starts(";") {
			t = t[1:]
		}
	}
	return nil, false
}
