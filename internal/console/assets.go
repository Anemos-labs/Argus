package console

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web
var assets embed.FS

// Only public, embedded files appear here. Neither API responses nor
// the sign-in handoff participate in the immutable asset namespace.
type consoleBundle struct {
	prefix        string
	index, sample staticFile
	files         map[string]staticFile
}

type staticFile struct {
	plain, compressed []byte
	tag, gzipTag      string
}

var bundle = sync.OnceValue(buildConsole)

func fingerprint(b []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func buildConsole() consoleBundle {
	entries, err := assets.ReadDir("web")
	if err != nil {
		panic(err)
	}
	files := make(map[string]staticFile)
	// One prefix pins relative module imports and fonts to a release.
	// A tab opened before an upgrade cannot mix two sets of modules.
	id := sha256.New()
	writer := gzip.NewWriter(nil)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == "index.html" || name == "login-handoff.js" {
			continue
		}
		data, err := assets.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		if name == "console.css" {
			data = consoleStyles(data)
		}
		f := encodeStatic(writer, name, data)
		files[name] = f
		fmt.Fprintf(id, "%s\x00%s\n", name, f.tag)
	}
	prefix := fmt.Sprintf("/ui/%x/", id.Sum(nil)[:16])
	page, err := assets.ReadFile("web/index.html")
	if err != nil {
		panic(err)
	}
	for _, attr := range []string{`href="`, `src="`} {
		page = bytes.ReplaceAll(page, []byte(attr+"./"), []byte(attr+prefix))
	}
	sample := bytes.Replace(page, []byte(`<html lang="en">`), []byte(`<html lang="en" data-argus-sample>`), 1)
	return consoleBundle{prefix: prefix, files: files,
		index: encodeStatic(writer, "index.html", page), sample: encodeStatic(writer, "index.html", sample)}
}

// console.css is a valid stylesheet for local tools. Flatten its ordered
// list of sibling imports once for the embedded UI. Fall back to native
// loading if the list ever includes a different CSS construct.
func consoleStyles(manifest []byte) []byte {
	var data bytes.Buffer
	for line := range strings.Lines(string(manifest)) {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), `@import "./`)
		if !ok || !strings.HasSuffix(name, `.css";`) || strings.Contains(name, "/") {
			return manifest
		}
		part, err := assets.ReadFile("web/" + strings.TrimSuffix(name, `";`))
		if err != nil {
			return manifest
		}
		data.Write(part)
		data.WriteByte('\n')
	}
	return data.Bytes()
}

func encodeStatic(writer *gzip.Writer, name string, data []byte) staticFile {
	f := staticFile{plain: data, tag: fingerprint(data)}
	switch path.Ext(name) {
	case ".css", ".js", ".svg", ".html":
		var buf bytes.Buffer
		writer.Reset(&buf)
		_, _ = writer.Write(data)
		_ = writer.Close()
		if buf.Len() < len(data) {
			f.compressed = buf.Bytes()
			f.gzipTag = fingerprint(f.compressed)
		}
	}
	return f
}

func acceptsGzip(header http.Header) bool {
	wildcard := false
	for _, line := range header.Values("Accept-Encoding") {
		for coding := range strings.SplitSeq(line, ",") {
			name, params, err := mime.ParseMediaType(strings.TrimSpace(coding))
			if err != nil || name != "gzip" && name != "*" {
				continue
			}
			enabled := true
			if value, ok := params["q"]; ok {
				q, err := strconv.ParseFloat(value, 64)
				enabled = err == nil && q > 0 && q <= 1
			}
			if name == "gzip" {
				return enabled
			}
			wildcard = enabled
		}
	}
	return wildcard
}

func (f staticFile) serve(w http.ResponseWriter, r *http.Request, name string) {
	data, tag := f.plain, f.tag
	if f.compressed != nil {
		w.Header().Add("Vary", "Accept-Encoding")
		if acceptsGzip(r.Header) {
			data, tag = f.compressed, f.gzipTag
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	switch path.Ext(name) {
	case ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	case ".woff2":
		w.Header().Set("Content-Type", "font/woff2")
	}
	w.Header().Set("ETag", `"`+tag+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
