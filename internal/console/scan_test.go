package console

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

func TestScanProjectEndpoint(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(71, "Atlas/Library", 200)
	const endpoint = atlasAPI + "map/scan"
	p := f.state().project(t, "71-701").Project
	in := map[string]string{"base": strings.Repeat("f", 40), "policyRevision": p.PolicyRevision}
	f.call(endpoint, in, 409)
	previous := archivedMapWith(t, f, p, map[string]string{
		"old.test.js": "import {Value} from './value'; Value()",
		"value.js":    "export function Value() { return 4 }",
	})
	req := archivedMapWith(t, f, p, map[string]string{
		"app.js":      "import {Value} from './value'; export function App(){return Value()}",
		"value.js":    "export function Value() { return 4 }",
		"demo/ref.js": "import {Value} from '../value'; Value()",
	})
	in["base"] = req.Base
	f.call("/api/projects/71-702/map/scan", in, 409)
	f.call("/api/projects/71-799/map/scan", in, 404)
	guest := httptest.NewRequestWithContext(t.Context(), "POST", "http://localhost:3700"+endpoint, strings.NewReader("{}"))
	guest.Header.Set("Content-Type", "application/json")
	guest.Header.Set("Origin", "http://localhost:3700")
	guest.Header.Set("X-Argus", "1")
	denied := httptest.NewRecorder()
	f.api.ServeHTTP(denied, guest)
	if denied.Code != 401 {
		t.Fatal("unauthenticated scan returned", denied.Code)
	}
	f.call(endpoint, nil, 405)
	for _, field := range []string{"repo", "dir", "paths", "cacheDir", "head", "installation", "fixturePaths"} {
		in[field] = "other"
		f.call(endpoint, in, 400)
		delete(in, field)
	}
	for _, k := range []string{"base", "policyRevision"} {
		old := in[k]
		in[k] = ""
		f.call(endpoint, in, 400)
		in[k] = "changed"
		f.call(endpoint, in, 409)
		in[k] = old
	}
	f.s.scanMu.Lock()
	f.call(endpoint, in, 429)
	f.s.scanMu.Unlock()
	scan := func(files, links int) {
		t.Helper()
		data := f.call(endpoint, in, 200)
		var report codemap.ScanReport
		if err := json.Unmarshal(data, &report); err != nil || report.Base != req.Base || report.Indexed != 4 || len(report.Files) != files || report.Links != links {
			t.Fatal(report, err)
		}
		for _, v := range []string{"fixture.go", "Value", "export function", req.CacheDir, req.Dir, "old.test.js", "scanKey", "scanChanges"} {
			if bytes.Contains(data, []byte(v)) {
				t.Fatal("unexpected response field", v)
			}
		}
		if files == 2 {
			if bytes.Contains(data, []byte("demo/ref.js")) || report.Changes != nil {
				t.Fatal("included configured fixture or a comparison from another scope")
			}
		} else if c := report.Changes; c == nil || c.Base != previous.Base || len(c.Rows) != 3 ||
			c.Rows[2].TestDistance != 1 || c.Rows[2].EarlierCaller != nil || report.Files[c.Rows[2].File].Path != "value.js" {
			t.Fatal("missing comparison with earlier map", c)
		}
	}
	scan(3, 2)
	f.s.mu.Lock()
	live := f.s.db.project(p.ID)
	live.FixturePaths = []string{"demo/**"}
	live.PolicyRevision = "updated"
	f.s.mu.Unlock()
	f.call(endpoint, in, 409)
	in["policyRevision"] = "updated"
	scan(2, 1)
	if err := codemap.Remove(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	f.call(endpoint, in, 409)
}
