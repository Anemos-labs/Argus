package codemap

import (
	"path"
	"strings"
)

const maxTestPaths = 24

func candidateTest(p string, f *file) bool {
	if f == nil {
		return false
	}
	kind := parserKind(p)
	if f.Test && kind != "JavaScript" && kind != "TypeScript" {
		return true
	}
	name := path.Base(p)
	switch kind {
	case "Go":
		return strings.HasSuffix(name, "_test.go")
	case "Python":
		return path.Ext(name) == ".py" && (strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py"))
	case "JavaScript", "TypeScript":
		stem := strings.TrimSuffix(name, path.Ext(name))
		if strings.HasSuffix(stem, ".d") {
			return false
		}
		if strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.Contains("/"+p, "/__tests__/") {
			return true
		}
		// Projects can pass explicit names to a runner. A generic helper
		// under tests/ or a tool that imports a runner is weak evidence on
		// its own, so require both a test location and a runner import.
		dir := "/" + path.Dir(p) + "/"
		return f.Test && (strings.Contains(dir, "/test/") || strings.Contains(dir, "/tests/") || strings.Contains(dir, "/e2e/") ||
			stem == "test" || strings.HasPrefix(stem, "test-") || strings.HasSuffix(stem, "-test") || strings.HasSuffix(stem, "_test"))
	case "Java":
		if strings.Contains("/"+p, "/src/main/") {
			return false
		}
		return strings.HasSuffix(name, "Test.java") || strings.HasSuffix(name, "Tests.java") || strings.HasSuffix(name, "IT.java")
	case "C#":
		stem := strings.TrimSuffix(name, path.Ext(name))
		return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "Specs")
	case "Rust":
		dir := path.Dir(p)
		return path.Ext(name) == ".rs" && (path.Base(dir) == "tests" || name == "main.rs" && path.Base(path.Dir(dir)) == "tests")
	}
	return false
}

// Select from the complete reverse traversal before sampling the caller list.
// Changed tests take priority, followed by nearest dependent test sources.
// A deleted or skipped file can explain impact but cannot be a test target.
func (r *Report) selectTests(delta tree, callers []string, base, next map[string]*file) {
	add := func(p string, f *file) {
		if !candidateTest(p, f) {
			return
		}
		if len(r.TestPaths) >= maxTestPaths {
			r.Truncated = true
			return
		}
		r.TestPaths = append(r.TestPaths, p)
	}
	for _, d := range delta.files {
		add(d.path, next[d.path])
	}
	for _, p := range callers {
		add(p, base[p])
	}
}
