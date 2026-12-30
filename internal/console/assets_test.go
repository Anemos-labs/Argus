package console

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestVersionedStylesRetainCascadeAndEveryModule(t *testing.T) {
	ui := bundle()
	if !regexp.MustCompile(`^/ui/[a-f0-9]{32}/$`).MatchString(ui.prefix) {
		t.Fatal("expected a content version")
	}
	manifest, err := assets.ReadFile("web/console.css")
	if err != nil {
		t.Fatal(err)
	}
	body := ui.files["console.css"].plain
	if bytes.Contains(body, []byte("@import")) || bytes.Equal(body, manifest) {
		t.Fatal("expected one complete stylesheet")
	}
	start := 0
	names := map[string]bool{}
	for _, match := range regexp.MustCompile(`@import "\./([a-z.-]+)";`).FindAllSubmatch(manifest, -1) {
		name := string(match[1])
		file, ok := ui.files[name]
		if !ok || names[name] || !bytes.HasPrefix(body[start:], file.plain) {
			t.Fatal("missing, duplicated or reordered stylesheet", name)
		}
		names[name] = true
		start += len(file.plain) + 1
	}
	if start != len(body) {
		t.Fatal("extra content after final stylesheet")
	}
	for name := range ui.files {
		if strings.HasSuffix(name, ".css") && name != "console.css" && !names[name] {
			t.Fatal("unused stylesheet", name)
		}
	}
	for _, page := range []staticFile{ui.index, ui.sample} {
		s := string(page.plain)
		if strings.Contains(s, `="./`) || strings.Count(s, `rel="stylesheet"`) != 1 {
			t.Fatal("expected pinned script, fonts and stylesheet")
		}
		for _, asset := range []string{"app.js", "ui.js", "appearance.js", "inter.woff2", "console.css", "icon.svg"} {
			if !strings.Contains(s, ui.prefix+asset) {
				t.Fatal("asset missing from document", asset)
			}
		}
	}
	if ui.index.tag == ui.sample.tag {
		t.Fatal("sample and regular HTML share a validator")
	}
	if !bytes.Equal(consoleStyles([]byte("p { color: red }")), []byte("p { color: red }")) {
		t.Fatal("unexpected CSS must pass through intact")
	}
}

func staticResponse(handler http.Handler, method, url, encoding, tag string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, nil)
	if encoding != "" {
		req.Header.Add("Accept-Encoding", encoding)
	}
	if tag != "" {
		req.Header.Add("If-None-Match", tag)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestCacheOnlyPinnedStaticAssets(t *testing.T) {
	ui := bundle()
	files := consoleFiles()
	for _, name := range []string{"app.js", "console.css", "inter.woff2", "icon.svg", ""} {
		f := ui.files[name]
		path := ui.prefix + name
		cache := "private, max-age=31536000, immutable"
		if name == "" {
			path = "/"
			f = ui.index
			cache = "no-cache"
		}
		plain := staticResponse(files, "GET", path, "", "")
		tag := plain.Header().Get("ETag")
		if plain.Code != 200 || plain.Header().Get("Cache-Control") != cache || tag == "" ||
			!bytes.Equal(plain.Body.Bytes(), f.plain) || plain.Header().Get("Content-Encoding") != "" {
			t.Fatal(name, plain.Code, plain.Header())
		}
		gz := staticResponse(files, "GET", path, "br, gzip", "")
		if name == "inter.woff2" {
			if gz.Header().Get("Content-Encoding") != "" || !bytes.Equal(gz.Body.Bytes(), f.plain) {
				t.Fatal("recompressed font")
			}
			continue
		}
		compressedTag := gz.Header().Get("ETag")
		if gz.Code != 200 || compressedTag == tag || compressedTag == "" || gz.Body.Len() >= plain.Body.Len() ||
			gz.Header().Get("Content-Encoding") != "gzip" || gz.Header().Get("Vary") != "Accept-Encoding" ||
			plain.Header().Get("Vary") != "Accept-Encoding" || gz.Header().Get("Content-Type") != plain.Header().Get("Content-Type") {
			t.Fatal(name, gz.Header())
		}
		reader, err := gzip.NewReader(gz.Body)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil || reader.Close() != nil || !bytes.Equal(data, f.plain) {
			t.Fatal("changed compressed asset", name)
		}
		stale := staticResponse(files, "GET", path, "gzip", tag)
		if stale.Code != 200 {
			t.Fatal("a different representation matched")
		}
		current := staticResponse(files, "GET", path, "gzip", compressedTag)
		if current.Code != 304 || current.Body.Len() != 0 || current.Header().Get("ETag") != compressedTag ||
			current.Header().Get("Vary") != "Accept-Encoding" || current.Header().Get("Cache-Control") != cache {
			t.Fatal("revalidation", current.Code, current.Header())
		}
		head := staticResponse(files, "HEAD", path, "gzip", "")
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != compressedTag {
			t.Fatal("HEAD", name)
		}
	}
	for _, path := range []string{ui.prefix + "index.html", ui.prefix + "login-handoff.js", ui.prefix + "nested/app.js",
		"/ui/other/app.js", ui.prefix, ui.prefix + "missing.js"} {
		w := staticResponse(files, "GET", path, "gzip", "")
		if w.Code != 404 || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Fatal("unexpected match", path, w.Code)
		}
	}
	direct := staticResponse(files, "GET", "/app.js", "gzip", "")
	if direct.Code != 200 || direct.Header().Get("Cache-Control") != "no-cache" || !bytes.Equal(direct.Body.Bytes(), ui.files["app.js"].plain) {
		t.Fatal("older tabs still need direct asset paths")
	}
}

func TestGzipNegotiation(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"", false}, {"identity", false}, {"br, *", true}, {"GZip; q=0.5", true}, {"gzip; q=0", false},
		{"deflate, *;q=0.9, gzip;q=0.000", false}, {"gzip; q=broken", false}, {"*;q=0", false}, {"br, gzip, zstd", true},
	} {
		if acceptsGzip(http.Header{"Accept-Encoding": {tc.header}}) != tc.want {
			t.Fatal(tc.header)
		}
	}
}
