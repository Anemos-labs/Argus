package console

import (
	"io/fs"
	"net/http"
	"strings"
)

func consoleFiles() http.Handler {
	ui := bundle()
	root, _ := fs.Sub(assets, "web")
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, ui.prefix); ok {
			f, exists := ui.files[name]
			if !exists {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
			f.serve(w, r, name)
			return
		}
		// The document always revalidates, including after a rollback.
		// Keep unversioned files available for existing tabs and tools.
		if strings.Contains(strings.TrimPrefix(r.URL.Path, "/"), "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			ui.index.serve(w, r, "index.html")
			return
		}
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		files.ServeHTTP(w, r)
	})
}

// SampleHandler is the complete handler for the standalone demo process.
// This process has no service, API routes, login, Git repository or state.
// A marker in its own HTML document selects the browser's sample workspace.
func SampleHandler(host string) http.Handler {
	ui := bundle()
	files := consoleFiles()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'none'; worker-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != host || (r.Method != "GET" && r.Method != "HEAD") || r.URL.Path == "/login-handoff.js" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-store")
			ui.sample.serve(w, r, "index.html")
			return
		}
		files.ServeHTTP(w, r)
	})
}
