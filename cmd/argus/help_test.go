package main

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHelpIsSpecificToTheTask(t *testing.T) {
	dir := t.TempDir()
	root := invoke(t, dir, 0)
	if len(strings.Split(root, "\n")) > 18 || !strings.Contains(root, "argus check --staged") {
		t.Fatal("missing quick start", root)
	}
	for _, arg := range []string{"help", "-h", "--help"} {
		if root != invoke(t, dir, 0, arg) {
			t.Fatal("inconsistent overview")
		}
	}
	for _, test := range []struct {
		command, show, omit string
	}{
		{"check", "--staged --unstaged --worktree --tests --task --base HEAD~1 --head --plan --fail-on-gaps --html --json --coverage --test-coverage", "scan"},
		{"scan", "--staged --worktree --tests --task --base --head --html --json --coverage --test-coverage", "--plan --unstaged --fail-on-gaps"},
		{"demo", "browser sample Ctrl+C", "--staged --base --tests --task --html --json --coverage --plan"},
	} {
		text := invoke(t, dir, 0, "help", test.command)
		if !strings.Contains(text, "argus "+test.command) || text != invoke(t, dir, 0, test.command, "--help") ||
			text != invoke(t, dir, 0, test.command, "-h") {
			t.Fatal("inconsistent command help", test.command)
		}
		for _, word := range strings.Fields(test.show) {
			if !strings.Contains(text, word) {
				t.Fatal("missing", word, test.command)
			}
		}
		for _, word := range strings.Fields(test.omit) {
			if strings.Contains(text, word) {
				t.Fatal("unrelated help", word, test.command)
			}
		}
		for _, line := range strings.Split(text, "\n") {
			if utf8.RuneCountInString(line) > 80 {
				t.Fatal("help overflows a terminal", line)
			}
		}
	}
}

func TestHelpDoesNotGuessOrRepeatLocalInput(t *testing.T) {
	dir := t.TempDir()
	for _, test := range []struct{ args, want string }{
		{"help private-file", "argus help check"},
		{"help scan private-file", "argus help scan"},
		{"scan --unstaged", "argus check --unstaged"},
		{"scan --fail-on-gaps", "argus check --fail-on-gaps"},
		{"scan --plan private-file", "argus check --plan"},
		{"check private-file", "argus check --base"},
		{"scan --private-file=--plan", "argus scan --help"},
		{"check --private-file --coverage", "argus check --help"},
	} {
		out := invoke(t, dir, 2, strings.Fields(test.args)...)
		if strings.Contains(out, "private-file") || !strings.Contains(out, test.want) {
			t.Fatal("missing safe next step", test.args)
		}
	}
}

func TestEmptyComparisonOffersOnlyAnAvailableCommand(t *testing.T) {
	dir, git, write := cliRepo(t)
	const last = "argus check --base HEAD~1"
	empty := func(need, avoid string, args ...string) {
		t.Helper()
		text := invoke(t, dir, 0, append([]string{"check"}, args...)...)
		if !strings.Contains(text, "No changes in this comparison.") || !strings.Contains(text, need) || strings.Contains(text, avoid) {
			t.Fatal(text)
		}
	}
	empty("after staging", "argus ")
	write("price.ts", "export const price = 5;\n")
	git("add", "price.ts")
	git("commit", "-m", "First commit")
	empty("argus scan", last)
	empty("argus check --staged", last, "--unstaged")
	empty("argus check --unstaged", last, "--staged")
	write("price.ts", "export const price = 6;\n")
	git("commit", "-am", "Price change")
	empty(last, "argus scan")
	if out := invoke(t, dir, 0, "check", "--base", "HEAD~1"); strings.Contains(out, "No changes") || !strings.Contains(out, "1 path") {
		t.Fatal("suggested command failed", out)
	}
	write("price.ts", "export const price = 7;\n")
	git("add", "price.ts")
	write("price.ts", "export const price = 6;\n")
	empty("argus check --staged", last)
}

func TestEmptyHintRespectsTheFirstParentAndShallowHistory(t *testing.T) {
	dir, git, write := cliRepo(t)
	commitFile := func(name string) {
		write(name, "export const price = 1;\n")
		git("add", name)
		git("commit", "-m", "Add "+name)
	}
	commitFile("one.ts")
	git("switch", "-c", "topic")
	commitFile("two.ts")
	git("switch", "main")
	commitFile("three.ts")
	git("merge", "--no-ff", "-m", "Merge topic", "topic")
	if !strings.Contains(invoke(t, dir, 0, "check"), "argus check --base HEAD~1") {
		t.Fatal("missing command after merge")
	}
	changes := invoke(t, dir, 0, "check", "--base", "HEAD~1", "--json")
	var report struct{ Changes []struct{ Path string } }
	if err := json.Unmarshal([]byte(changes), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Changes) != 1 || report.Changes[0].Path != "two.ts" {
		t.Fatal("last commit should compare against the first parent")
	}
	// Keep all the Git objects while marking the tip as shallow, like
	// a CI checkout with only one reachable commit.
	write(".git/shallow", git("rev-parse", "HEAD")+"\n")
	text := invoke(t, dir, 0, "check")
	if strings.Contains(text, "HEAD~1") || !strings.Contains(text, "argus scan") {
		t.Fatal("a parent outside the checkout was suggested")
	}
}
