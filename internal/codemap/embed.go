package codemap

import (
	"bytes"
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Match real line comments to package variables. Doc alone misses a valid
// directive separated from the declaration by empty lines.
func (f *file) parseGoEmbeds(src []byte, positions *token.File, tree *ast.File) {
	if positions == nil {
		return
	}
	directives := map[int]bool{}
	for _, group := range tree.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "//go:embed ") || strings.HasPrefix(c.Text, "//go:embed\t") {
				directives[positions.Offset(c.Pos())] = true
			}
		}
	}
	if len(directives) == 0 {
		return
	}
	variables := map[int]bool{}
	for _, decl := range tree.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			continue
		}
		for _, spec := range d.Specs {
			v, ok := spec.(*ast.ValueSpec)
			if !ok || len(v.Names) != 1 || len(v.Values) != 0 || v.Type == nil {
				continue
			}
			pos := d.TokPos
			if d.Lparen.IsValid() {
				pos = v.Pos()
			}
			variables[positions.Offset(pos)] = true
		}
	}
	var pending [][]byte
	for offset, rest := 0, src; len(rest) > 0; {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		trim := bytes.TrimLeft(line, " \t\r")
		start := offset + len(line) - len(trim)
		rest, offset = next, offset+len(line)+1
		if len(trim) == 0 {
			continue
		}
		if bytes.HasPrefix(trim, []byte("//")) {
			if directives[start] {
				pending = append(pending, trim[len("//go:embed"):])
			}
			continue
		}
		if variables[start] {
			for _, args := range pending {
				f.embedPatterns(string(args))
			}
		}
		pending = pending[:0]
	}
}

func (f *file) embedPatterns(args string) {
	for args = strings.TrimSpace(args); args != ""; args = strings.TrimSpace(args) {
		var pattern string
		if args[0] == '"' || args[0] == '`' {
			quoted, err := strconv.QuotedPrefix(args)
			if err != nil {
				f.Partial = true
				return
			}
			pattern, err = strconv.Unquote(quoted)
			args = args[len(quoted):]
			if err != nil || args != "" && strings.IndexFunc(args, unicode.IsSpace) != 0 {
				f.Partial = true
				return
			}
		} else {
			end := strings.IndexFunc(args, unicode.IsSpace)
			if end < 0 {
				end = len(args)
			}
			pattern, args = args[:end], args[end:]
		}
		glob := strings.TrimPrefix(pattern, "all:")
		if !safePath(glob) || strings.Contains(glob, ":") || !f.keep(pattern) {
			f.Partial = true
			continue
		}
		if _, err := path.Match(glob, ""); err != nil {
			f.Partial = true
			continue
		}
		f.Embeds = append(f.Embeds, strings.Clone(pattern))
	}
}

// A pattern may match a file or any directory containing it. Only the
// recursively traversed suffix skips hidden paths. E.g. assets/* matches
// assets/.app.js directly but not assets/lib/_internal.js.
func matchesEmbed(pattern, relative string, all bool) bool {
	end := 0
	for range strings.Count(pattern, "/") {
		i := strings.IndexByte(relative[end:], '/')
		if i < 0 {
			return false
		}
		end += i + 1
	}
	base, tail, _ := strings.Cut(relative[end:], "/")
	if !all {
		for part := range strings.SplitSeq(tail, "/") {
			if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
				return false
			}
		}
	}
	match, _ := path.Match(pattern, relative[:end+len(base)])
	return match
}

// Bound wildcard work even if thousands of repeated patterns deduplicate
// into a single edge. No filesystem expansion or file reads are involved.
const maxEmbedVisits = 100_000

func (r *resolver) embedEdges(p string, f *file, paths []string, add func(string, string)) {
	dir, _ := path.Split(p)
	mod := r.ancestor(p, "go.mod")
	for _, spec := range f.Embeds {
		pattern, all := strings.CutPrefix(spec, "all:")
		prefix := pattern
		if i := strings.IndexAny(prefix, "*?["); i >= 0 {
			prefix = prefix[:i]
		}
		prefix = dir + prefix
		first, _ := slices.BinarySearch(paths, prefix)
		for _, target := range paths[first:] {
			if !strings.HasPrefix(target, prefix) {
				break
			}
			if r.embedVisits >= maxEmbedVisits {
				r.partial = true
				return
			}
			r.embedVisits++
			if matchesEmbed(pattern, target[len(dir):], all) && r.ancestor(target, "go.mod") == mod {
				add(target, "embeds")
			}
		}
	}
}
