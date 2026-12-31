package supply

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func removedNodeTests(before, after []byte) []string {
	_, removed := InspectScripts(before, after)
	return removed
}

func testListManifest(t *testing.T, command string) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"private":         true,
		"scripts":         map[string]string{"test": command, "test:embedded": "node --test --test-concurrency=1 embedded.cjs"},
		"devDependencies": map[string]string{"browser": "1.2.3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRemovedNodeTests(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		want                []string
	}{
		{
			"trim browser suite while keeping separate embedded suite",
			"node --test --test-concurrency=1 main.cjs alpha.cjs beta.cjs views.cjs batch.cjs jobs.cjs plan.cjs users.cjs stats.cjs end.cjs",
			"node --test --test-concurrency=1 main.cjs views.cjs jobs.cjs users.cjs end.cjs",
			[]string{"alpha.cjs", "beta.cjs", "batch.cjs", "plan.cjs", "stats.cjs"},
		},
		{
			"first and last paths",
			"node --test suites/ui/app.test.js keep.cjs lib_v2/Sample-2.mjs",
			"node --test keep.cjs",
			[]string{"suites/ui/app.test.js", "lib_v2/Sample-2.mjs"},
		},
		{
			"same basename in distinct directories",
			"node --test --test-concurrency=12 ui/main.js cli/main.js api/main.js",
			"node --test --test-concurrency=12 ui/main.js api/main.js",
			[]string{"cli/main.js"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := testListManifest(t, tc.before), testListManifest(t, tc.after)
			if got := removedNodeTests(before, after); !slices.Equal(got, tc.want) {
				t.Fatalf("removed paths = %v, want %v", got, tc.want)
			}
			if !scriptsOnly(before, after) || removedNodeTests(after, before) != nil {
				t.Fatal("additions cannot count as removals")
			}
		})
	}
}

func TestRemovedNodeTestsRequiresStrictSubsequence(t *testing.T) {
	before := testListManifest(t, "node --test a.js b.js c.js d.js")
	for _, command := range []string{
		"node --test", "node --test ", "node --test a.js b.js c.js d.js",
		"node --test a.js c.js b.js", "node --test d.js a.js", "node --test c.js c.js",
		"node --test a.js new.js", "node --test A.js", "node --test a.js c.cjs",
		"node --test --test-concurrency=1 b.js c.js", "node --test a.js b.js && echo done",
		"node --test a.js  b.js", "node --test a.js b.js ", "node --test a.js b.js\n",
	} {
		if removedNodeTests(before, testListManifest(t, command)) != nil {
			t.Errorf("accepted unsupported replacement %q", command)
		}
	}
	old := testListManifest(t, "node --test --test-concurrency=1 a.js b.js")
	for _, command := range []string{"node --test b.js", "node --test --test-concurrency=2 b.js"} {
		if removedNodeTests(old, testListManifest(t, command)) != nil {
			t.Error("accepted a changed concurrency option")
		}
	}
}

func TestRemovedNodeTestsRejectsAmbiguousCommands(t *testing.T) {
	for _, prefix := range []string{
		" node --test ", "node  --test ", "node\t--test ", "NODE_OPTIONS=x node --test ",
		"node --test-concurrency=1 --test ", "node --test -- ", "node --test --watch ",
		"node --test --test-concurrency 1 ", "node --test --test-concurrency= ",
		"node --test --test-concurrency=0 ", "node --test --test-concurrency=-1 ",
		"node --test --test-concurrency=01 ", "node --test --test-concurrency=+1 ",
		"node --test --test-concurrency=1.5 ", "node --test --test-concurrency=9007199254740992 ",
		"node --test --test-concurrency=1 --test-concurrency=1 ",
	} {
		if removedNodeTests(testListManifest(t, prefix+"a.js b.js"), testListManifest(t, prefix+"b.js")) != nil {
			t.Errorf("accepted prefix %q", prefix)
		}
	}
	after := testListManifest(t, "node --test keep.js end.js")
	for _, candidate := range []string{
		"", "keep.js", "KEEP.js", "other.ts", "other.JS", "file.js.extra", "file",
		"./file.js", "../file.js", "folder/./file.js", "folder/../file.js", "folder//file.js",
		"/file.js", "C:/file.js", `folder\file.js`, "-f.js", "--test-name-pattern=x.js",
		"tests/-x.js", ".hidden.js", "a..b.js", "*.js", "**/*.js", "[a-b].js", "file?.js",
		"{a,b}.js", "a.js;echo", "a;echo.js", "keep.js|more.js", "a&b.js", ">out.js",
		"$dir/file.js", "$(name).js", "`name`.js", "'quoted.js'", `"quoted.js"`,
		"one two.js", "one\ttwo.js", "one\ntwo.js", "one\u00a0two.js", "one\x00two.js",
		"one\u202etwo.js", "é.js", strings.Repeat("x", 253) + ".js", strings.Repeat("aa/", 1400) + "long.js",
	} {
		before := testListManifest(t, "node --test keep.js "+candidate+" end.js")
		if removedNodeTests(before, after) != nil {
			t.Errorf("accepted ambiguous argument %.60q", candidate)
		}
	}
}

func TestRemovedNodeTestsRequiresEntireManifestAndSingleScriptEdit(t *testing.T) {
	before := testListManifest(t, "node --test first.js last.js")
	after := testListManifest(t, "node --test last.js")
	for _, other := range [][]byte{
		nil, {}, bytes.Repeat([]byte(" "), MaxInputBytes+1),
		bytes.Replace(after, []byte("1.2.3"), []byte("1.2.4"), 1),
		bytes.Replace(after, []byte("embedded.cjs"), []byte("extra.cjs"), 1),
		bytes.Replace(after, []byte(`"test":`), []byte(`"new":"extra","test":`), 1),
		bytes.Replace(after, []byte(`"test":`), []byte(`"test":"duplicate","test":`), 1),
	} {
		if removedNodeTests(before, other) != nil {
			t.Fatal("accepted a missing, invalid or mixed edit")
		}
	}
	for _, hook := range []string{"pretest", "posttest", "PreTest", "TEST"} {
		addHook := func(data []byte) []byte {
			return bytes.Replace(data, []byte(`"scripts":{`), []byte(`"scripts":{"`+hook+`":"unchanged",`), 1)
		}
		a, b := addHook(before), addHook(after)
		if !scriptsOnly(a, b) || removedNodeTests(a, b) != nil {
			t.Errorf("did not retain ordinary automation review with %s", hook)
		}
	}
}
