package console

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed web
var assets embed.FS

func consoleFiles() http.Handler {
	root, _ := fs.Sub(assets, "web")
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// UI routes use fragments. Serve only the shell and explicit files,
		// and revalidate JS modules on every deployment.
		if r.URL.Path != "/" && strings.Contains(strings.TrimPrefix(r.URL.Path, "/"), "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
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
	page, _ := assets.ReadFile("web/index.html")
	page = bytes.Replace(page, []byte(`<html lang="en">`), []byte(`<html lang="en" data-argus-sample>`), 1)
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
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
			return
		}
		files.ServeHTTP(w, r)
	})
}
