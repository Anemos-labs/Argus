package codemap

import (
	"path"
	"strings"
)

// Store only unresolved script references, so that a moved or deleted
// entry point is resolved again even when the launcher hasn't changed.
type nodeLaunch struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
}

func nodeFile(name string) bool {
	switch path.Ext(name) {
	case ".js", ".cjs", ".mjs":
		return true
	case ".ts", ".cts", ".mts":
		return !strings.HasSuffix(strings.TrimSuffix(name, path.Ext(name)), ".d")
	}
	return false
}

func (f *file) nodeLaunches(name string, t jsExpr) {
	b := nodeImports(name, t)
	if len(b) == 0 {
		return
	}
	for i := range t {
		if i > 0 && t[i-1:].starts(".") {
			continue
		}
		callee, n := b.callee(t[i:])
		switch callee {
		case "worker_threads.Worker":
			if i == 0 || !t[i-1:].starts("new") {
				continue
			}
		case "child_process.spawn", "child_process.spawnSync", "child_process.execFile", "child_process.execFileSync", "child_process.fork":
		default:
			continue
		}
		args, _ := t[i+n:].group("(")
		spec := b.script(callee, args)
		if nodeFile(spec) {
			if !relativeImport(spec) {
				spec = "./" + spec
			}
			if f.keep(spec) {
				f.Launches = append(f.Launches, nodeLaunch{Path: strings.Clone(spec), Offset: int(t[i].offset)})
			}
		}
	}
}

func (b nodeBindings) script(callee string, args []jsExpr) string {
	if len(args) == 0 {
		return ""
	}
	entry, rest := args[0], args[1:]
	worker := callee == "worker_threads.Worker"
	fork := callee == "child_process.fork"
	if fork {
		if len(rest) > 0 && rest[0].starts("[") {
			if _, n := rest[0].group("["); n != len(rest[0]) {
				return ""
			}
			rest = rest[1:]
		}
	} else if !worker {
		// A literal "node" depends on PATH. Only process.execPath identifies
		// the Node runtime. Never search later arguments for a filename.
		if len(rest) == 0 || len(entry) != 3 || !entry.name() || b[entry[0].word] != "process" || !entry[1:].is(".", "execPath") {
			return ""
		}
		argv, n := rest[0].group("[")
		if len(argv) == 0 || n != len(rest[0]) {
			return ""
		}
		entry, rest = argv[0], rest[1:]
		if callee == "child_process.execFile" && len(rest) == 2 && rest[0].starts("{") {
			rest = rest[:1]
		}
	}
	local, ok := b.options(rest, worker)
	if !ok {
		return ""
	}
	if local && entry[0].literal {
		return scriptLiteral(entry)
	}
	if worker || fork {
		if script := b.moduleURL(entry); script != "" {
			return script
		}
	}
	return b.modulePath(entry)
}

// An omitted cwd works only with paths already anchored to this module.
// Never assume that the test runner started in the test file's directory.
func (b nodeBindings) options(rest []jsExpr, worker bool) (bool, bool) {
	if len(rest) > 1 {
		return false, false
	}
	local := false
	if len(rest) == 1 {
		options, n := rest[0].group("{")
		if n == 0 || n != len(rest[0]) {
			return false, false
		}
		for _, field := range options {
			if !field.name() && !field[0].literal || len(field) > 1 && !field[1:].starts(":") {
				return false, false
			}
			// Skip spreads, computed keys and unknown launch modes. Other
			// arguments, environment variables and data never become facts.
			switch field[0].word {
			case "cwd":
				if worker || local || len(field) < 3 || !b.localDir(field[2:]) {
					return false, false
				}
				local = true
			case "eval", "shell", "windowsVerbatimArguments":
				if !field[1:].is(":", "false") {
					return false, false
				}
			case "", "__proto__", "execArgv", "execPath":
				return false, false
			}
		}
	}
	return local, true
}

func (b nodeBindings) modulePath(entry jsExpr) string {
	target, n := b.callee(entry)
	if n == 0 {
		return ""
	}
	parts, end := entry[n:].group("(")
	if n+end != len(entry) {
		return ""
	}
	switch target {
	case "url.fileURLToPath":
		if len(parts) == 1 {
			return b.moduleURL(parts[0])
		}
	case "path.join", "path.resolve":
		if len(parts) < 2 || !b.localDir(parts[0]) {
			return ""
		}
		var dirs []string
		for _, part := range parts[1:] {
			segment := scriptLiteral(part)
			if segment == "" {
				return ""
			}
			dirs = append(dirs, segment)
		}
		return strings.Join(dirs, "/")
	}
	return ""
}

func (b nodeBindings) moduleURL(t jsExpr) string {
	if !t.starts("new") {
		return ""
	}
	target, n := b.callee(t[1:])
	if target != "url.URL" {
		return ""
	}
	parts, end := t[1+n:].group("(")
	if 1+n+end != len(t) || len(parts) != 2 || !parts[1].is("import", ".", "meta", ".", "url") {
		return ""
	}
	return scriptLiteral(parts[0])
}

func (b nodeBindings) localDir(t jsExpr) bool {
	return b["__dirname"] == "__dirname" && t.is("__dirname") || t.is("import", ".", "meta", ".", "dirname")
}

func scriptLiteral(t jsExpr) string {
	if len(t) != 1 || !t[0].literal {
		return ""
	}
	spec := t[0].word
	if strings.HasPrefix(spec, "/") || strings.HasPrefix(spec, "-") ||
		strings.ContainsAny(spec, "\\:%?#\x00\t\n\r") || strings.TrimSpace(spec) != spec {
		return ""
	}
	return spec
}
