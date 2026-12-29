package supply

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const (
	actionFile = ".github/workflows/hidden-name.yml"
	jobHeader  = "jobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n"
)

func actionWorkflow(step string) []byte {
	return []byte(jobHeader + "      - " + step + "\n")
}

func actionRow(pkg, before, after string) Delta {
	return row("workflow.yml", "uses", pkg, before, after)
}

func TestActionsFilenames(t *testing.T) {
	data := actionWorkflow("uses: actions/checkout@v4")
	for _, base := range []string{"ci.yml", "build release.yaml", "dockerfile.yml"} {
		name := ".github/workflows/" + base
		if !Supported(name) {
			t.Errorf("missing support for %q", name)
		}
		check(t, Compare(name, nil, data), false,
			row("workflow."+strings.Split(base, ".")[1], "uses", "actions/checkout", "", "v4"))
	}
	for _, name := range []string{
		"workflow.yml", "other/.github/workflows/push.yml", ".github/a.yml", ".github/workflows/sub/ci.yml",
		".github/workflows/.yaml", ".github/workflows/ci.yml.old", ".github/workflows/ci.YML",
		".github/workflows/../ci.yml", ".github/workflows/ ci.yml", ".github/workflows/a\\ci.yml",
		".github/workflows/ci\u202e.yml", ".github/workflows/ci.yml ", ".github/workflows/ci.yml\x00",
	} {
		if actionsFilename(name) != "" || Supported(name) {
			t.Errorf("unexpected support for %q", name)
		}
	}
}

func TestActionsLiteralInventory(t *testing.T) {
	const text = `name: Example build
on:
  push:
  pull_request:
permissions:
  contents: read
jobs:
  test:
    name: Test service
    runs-on: ubuntu-latest
    env:
      LOCAL: example.invalid
    steps:
      # - uses: ignored/ignore@v1
      - uses: 'Actions/Checkout@v4' # pinned in this example
      - name: Set up environment
        id: setup
        uses: "actions/setup-node@v4.1.2"
        with:
          node-version: '20'
        env:
          MODE: test
      - run: echo done
        working-directory: ./project
        shell: bash
`
	data := []byte(strings.ReplaceAll(text, "\n", "\r\n"))
	check(t, Compare(actionFile, nil, data), false,
		actionRow("actions/checkout", "", "v4"), actionRow("actions/setup-node", "", "v4.1.2"))
	check(t, Compare(actionFile, data, nil), false,
		actionRow("actions/checkout", "v4", ""), actionRow("actions/setup-node", "v4.1.2", ""))
	check(t, Compare(actionFile, data, []byte(text)), false)
	check(t, Compare(actionFile, nil, actionWorkflow("run: echo done")), false)
	noActions := append([]byte("on: push\npermissions: read-all\n"), actionWorkflow("run: echo done")...)
	check(t, Compare(actionFile, nil, noActions), false)
}

func TestActionsMatchByPackageAndPrivateIdentity(t *testing.T) {
	first := actionWorkflow("id: first\n        uses: actions/checkout@v4")
	renamed := actionWorkflow("id: first\n        uses: actions/setup-node@v4")
	check(t, Compare(actionFile, first, renamed), false,
		actionRow("actions/checkout", "v4", ""), actionRow("actions/setup-node", "", "v4"))
	check(t, Compare(actionFile, actionWorkflow("uses: org/tool_name@v1"), actionWorkflow("uses: org/tool-name@v1")), false,
		actionRow("org/tool-name", "", "v1"), actionRow("org/tool_name", "v1", ""))
	before := actionWorkflow("uses: Actions/Checkout@v3\n      - uses: actions/setup-node@v4")
	after := actionWorkflow("uses: actions/setup-node@v4\n      - uses: actions/checkout@v3")
	check(t, Compare(actionFile, before, after), false)
	duplicate := actionWorkflow("id: one\n        uses: actions/cache@v2\n      - id: two\n        uses: actions/cache@v2")
	update := bytes.ReplaceAll(duplicate, []byte("@v2"), []byte("@v3"))
	want := actionRow("actions/cache", "v2", "v3")
	want.Count = 2
	check(t, Compare(actionFile, duplicate, update), false, want)
}

func TestActionsCommitMetadataAndPrivacy(t *testing.T) {
	const pkg = "example-org/demo-action"
	ref := func(v string) []byte {
		return actionWorkflow("name: hidden-step\n        id: internal_id\n        uses: " + pkg + "@" + v +
			" # hidden marker\n        with:\n          field: example.invalid")
	}
	a, b := strings.Repeat("ab12", 10), strings.Repeat("cafe", 10)
	add := actionRow(pkg, "", "commit")
	check(t, Compare(actionFile, nil, ref(a)), false, add)
	check(t, Compare(actionFile, ref(a), ref(strings.ToUpper(a))), false)
	changed := actionRow(pkg, "commit", "commit")
	changed.ChecksumChanged = true
	result := Compare(actionFile, ref(a), ref(b))
	check(t, result, false, changed)
	changed.Before = "2.3"
	check(t, Compare(actionFile, ref("2.3"), ref(b)), false, changed)
	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{a, b, "hidden", "build", "internal_id", "example.invalid", "marker"} {
		if bytes.Contains(wire, []byte(private)) {
			t.Fatal("private field in action summary")
		}
	}
}

func TestActionsUnsupportedReferencesDiscardFile(t *testing.T) {
	good := actionWorkflow("uses: actions/checkout@v3\n      - uses: actions/cache@v2")
	for _, ref := range []string{
		"actions/checkout@main", "actions/checkout@v1-rc", "actions/checkout@v01", "actions/checkout@1.2.3.4",
		"actions/checkout@12345678", "actions/checkout@" + strings.Repeat("a", 39),
		"actions/checkout@" + strings.Repeat("a", 41), "actions/checkout@" + strings.Repeat("z", 40),
		"actions/checkout@v4#note", "actions/checkout", "actions/checkout@v1@v2",
		"./local", "docker://image:latest", "https://example.invalid/owner/tool@v1",
		"example.invalid/tool@v1", "localhost/tool@v1", "owner/repo.invalid@v1",
		"owner/repo/subpath@v1", "owner_name/demo@v1", "owner/api-token@v1", "ghp-sample/repo@v1",
		"owner/ghp_sample@v1", "xox-example/repo@v1", "owner/abcdefghijklmnop@v1",
		"owner/sk_example@v1", "npm-example/repo@v1", "owner/github-pat-demo@v1", "owner/localhost@v1",
		"owner/secret@v1", "owner/repo@${{ matrix.version }}", "${{ inputs.action }}",
	} {
		bad := actionWorkflow("uses: actions/cache@v3\n      - uses: " + ref)
		check(t, Compare(actionFile, good, bad), true)
		check(t, Compare(actionFile, bad, good), true)
	}
}

func TestActionsUnsupportedStructureDiscardFile(t *testing.T) {
	good := actionWorkflow("uses: actions/checkout@v4")
	for _, suffix := range []string{
		"run: |\n          - uses: actions/demo@v1",
		"run: >-\n          uses: actions/demo@v1", "name: |2\n          uses: actions/demo@v1",
		"run: 'open\n        uses: actions/demo@v1\n        close'",
		"run: echo done\n        uses: actions/demo@v1", "run: echo done\n          uses: actions/demo@v1",
		"run: echo done\n        with:\n          field: example", "uses: owner/repo@v1\n        shell: bash",
		"name: only", "name: &anchor hello\n        uses: owner/repo@v1", "uses: *ref",
		"uses: !!str owner/repo@v1", "uses: \"owner/repo@v1", "uses: owner/repo@v1\n        uses: owner/other@v2",
		"uses: actions/checkout@v1\n      - uses: actions/checkout@v2",
		"id: step\n        run: echo one\n      - id: STEP\n        run: echo two",
		"uses: owner/repo@v1\n        with:\n          uses: owner/other@v1",
		"uses: owner/repo@v1\n        with:\n          nested:\n            key: value",
		"uses: owner/repo@v1\n        with: {key: value}", "uses: owner/repo@v1\n        <<: *defaults",
		"uses: owner/repo@v1\n        env:\n          MODE: a\n          MODE: b", "name: done\n        'uses': owner/repo@v1",
		"uses: owner/repo@v1\n        unexpected: data", "uses: owner/repo@v1\n        env:\n          A: ${{ inputs.var }}",
		"uses: owner/repo@v1\n        id: invalid value", "uses: owner/repo@v1\n         id: mismatch",
		"uses: owner/repo@v1\t", "uses: owner/repo@v1\x00", "uses: owner/repo@v1\xff",
	} {
		bad := actionWorkflow("uses: actions/cache@v1\n      - " + suffix)
		check(t, Compare(actionFile, good, bad), true)
		check(t, Compare(actionFile, bad, good), true)
	}
	for _, text := range []string{
		"", "# only a comment", "name: Example", "on: [push]\n" + string(good), "---\n" + string(good),
		"jobs:\n  build:\n    uses: owner/repo@v1", "jobs:\n  build:\n    runs-on: ubuntu-latest",
		"jobs:\n  build:\n    steps: []", jobHeader + "      uses: actions/checkout@v4",
		jobHeader + "      -  uses: actions/checkout@v4", string(good) + string(good),
		"extra: value\n" + string(good), "env: scalar\n" + string(good), "jobs: value\n  build:\n    steps:\n      - run: echo done",
		"  " + string(good), "jobs:\n  - build:\n    steps:\n      - run: echo done",
	} {
		check(t, Compare(actionFile, good, []byte(text)), true)
	}
}

func TestActionsBounds(t *testing.T) {
	body := actionWorkflow("run: echo ok")
	maxLine := "#" + strings.Repeat("x", 8191)
	check(t, Compare(actionFile, nil, []byte(maxLine+"\n"+string(body))), false)
	check(t, Compare(actionFile, nil, []byte(maxLine+"x\n"+string(body))), true)
	full := append(bytes.Clone(body), bytes.Repeat([]byte{'\n'}, MaxInputBytes-len(body))...)
	check(t, Compare(actionFile, nil, full), false)
	if new(snapshot).parseActions(append(full, '\n')) {
		t.Fatal("oversized workflow accepted")
	}
	const line = "      - run: echo ok\n"
	many := jobHeader + strings.Repeat(line, maxRecords-4)
	check(t, Compare(actionFile, nil, []byte(many)), false)
	check(t, Compare(actionFile, nil, []byte(many+line)), true)
}

func BenchmarkActionCompare(b *testing.B) {
	for _, n := range []int{4, 128, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var workflow bytes.Buffer
			workflow.WriteString(jobHeader)
			for i := range n {
				fmt.Fprintf(&workflow, "      - uses: example-org/tool%04d@v1\n", i)
			}
			old := workflow.Bytes()
			next := bytes.ReplaceAll(old, []byte("@v1"), []byte("@v2"))
			b.ReportAllocs()
			b.SetBytes(int64(len(old) + len(next)))
			for b.Loop() {
				if got := Compare(actionFile, old, next); got.Total != n {
					b.Fatalf("got %d changes, want %d", got.Total, n)
				}
			}
		})
	}
}
