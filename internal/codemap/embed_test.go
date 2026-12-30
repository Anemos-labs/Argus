package codemap

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestGoEmbedMatchesGoList(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"go.mod": "module example.invalid/assets\ngo 1.22\n",
		"server/site.go": `package server
import "embed"

//go:embed web "styles/with space.css"
// prepare the dashboard

//go:embed ` + "`raw/a.js`" + ` assets/* all:extras
var Site embed.FS

var (
	//go:embed group/[ab]?.js
	Other embed.FS
)
`,
		"server/web/app.js":                      "",
		"server/web/_ignored.js":                 "",
		"server/web/.hidden.js":                  "",
		"server/web/other/page.html":             "",
		"server/web/custom/go.mod":               "module example.invalid/nested\n",
		"server/web/custom/nested.js":            "",
		"server/styles/with space.css":           "",
		"server/assets/.direct.js":               "",
		"server/assets/_also.js":                 "",
		"server/assets/inner/index.js":           "",
		"server/assets/inner/.hidden.js":         "",
		"server/assets/inner/_private/config.js": "",
		"server/extras/.hidden.js":               "",
		"server/extras/_private/config.js":       "",
		"server/group/ab.js":                     "",
		"server/group/cb.js":                     "",
		"server/raw/a.js":                        "",
		"web/app.js":                             "",
	})
	report := readReport(t, r.req)
	if report.Partial {
		t.Fatalf("incomplete map %+v", report)
	}
	var got []string
	for _, l := range report.Links {
		if l.From == "server/site.go" && l.Kind == "embeds" {
			got = append(got, strings.TrimPrefix(l.To, "server/"))
		}
	}
	// Ask the installed Go tool about this synthetic package only. The map
	// itself does not run Go, read a checkout, or invoke a build system.
	cmd := exec.CommandContext(t.Context(), "go", "list", "-f", "{{range .EmbedFiles}}{{println .}}{{end}}", "./server")
	cmd.Dir = r.req.Dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GOENV=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOPROXY=off"}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, output)
	}
	want := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(want) < 9 || !slices.Equal(got, want) {
		t.Fatalf("map %q, go list %q", got, want)
	}
}

func TestGoEmbedNeedsDirectiveAndVariable(t *testing.T) {
	for _, body := range []string{
		"var text = `\n//go:embed only.js\nvar fake string\n`",
		"//go:embed only.js\nfunc x(){}",
		"//go:embed only.js\n/* explanation */\nvar x string",
		"var a int //go:embed only.js\nvar x string",
		"//go:embed only.js\nvar x, y string",
		"//go:embed only.js\nvar x string = \"\"",
		"//go:embed only.js\nconst x = \"\"",
		"// go:embed only.js\nvar x string",
		"/*\n//go:embed only.js\n*/\nvar x string",
	} {
		f := parseFile("code.go", "", []byte("package p\nimport _ \"embed\"\n"+body))
		if len(f.Embeds) != 0 {
			t.Errorf("accepted %q: %v", body, f.Embeds)
		}
	}
	f := parseFile("code.go", "", []byte("package p\n//go:embed only.js\nvar x string"))
	if len(f.Embeds) != 0 {
		t.Error("accepted directive without import")
	}
	f = new(file)
	f.embedPatterns("../x.js /x.js ./x.js a//b all:../skip.js [ dangling:scheme")
	if !f.Partial || len(f.Embeds) != 0 {
		t.Fatalf("invalid patterns: %+v", f)
	}
}

func TestEmbedLimitsAndRebinding(t *testing.T) {
	source := func(pattern string) string {
		return "package site\nimport _ \"embed\"\n//go:embed " + pattern + "\nvar page string\n"
	}
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"site.go": source("a.js"), "a.js": "", "b.js": ""})
	first := readReport(t, r.req)
	assertLink(t, first, "site.go", "a.js", "embeds")
	r.req.Head = r.commit(map[string]string{"site.go": source("b.js")})
	review := readReport(t, r.req)
	assertLink(t, review, "site.go", "b.js", "embeds")
	// An unchanged pattern must also pick up a newly added file.
	r.req.Base = r.commit(map[string]string{"site.go": source("*.js")})
	r.req.Head = r.commit(map[string]string{"new.js": "export const value=1"})
	assertLink(t, readReport(t, r.req), "site.go", "new.js", "embeds")
	files := map[string]*file{"assets.go": {Embeds: []string{"*"}}}
	for i := range maxFileEdges + 10 {
		files[fmt.Sprintf("asset%d.js", i)] = &file{}
	}
	g, err := resolve(t.Context(), files)
	if err != nil || !g.partial || len(g.links) != maxFileEdges {
		t.Fatalf("bounded links %d partial=%v err=%v", len(g.links), g.partial, err)
	}
	resolver := resolver{files: files, embedVisits: maxEmbedVisits - 1}
	visits := 0
	resolver.embedEdges("assets.go", files["assets.go"], g.paths, func(string, string) { visits++ })
	if !resolver.partial || visits != 1 {
		t.Errorf("wildcard visit limit ignored: %d", visits)
	}
}
