// Command argus previews Git changes, scans a local repository and offers
// a standalone sample console. These commands do not contact a model.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/anemos-labs/argus/internal/localcheck"
	"github.com/anemos-labs/argus/internal/testcoverage"
)

const help = `Argus  ·  Local review tools

  argus check                  Staged and unstaged edits to tracked files
  argus check --tests          Suggested test order and files to check by hand
  argus check --staged         Changes ready to commit
  argus check --unstaged       Edits since staging
  argus check --base main      Commits on this branch since it split from main
  argus check --base main --staged
                               Branch commits plus the changes staged for the next commit
  argus check --base main --worktree
                               Branch commits plus all tracked edits
  argus check --base B --head H
                               PR changes at commit H since it split from B
  argus check --plan plan.json Follow selected findings from a saved fix plan
  argus scan                   Check the whole project at the current commit
  argus scan --worktree        Scan the project with your tracked edits
  argus scan --staged          Scan the project as it would be committed
  argus scan --tests           Where to check or extend tests first
  argus scan --base main       Compare the full scan with the branch point
  argus scan --head H          Scan commit H without checking it out
  argus demo                   Explore a sample review in your browser

Run check and scan in a Git worktree. New files enter scope after git add.
Check suggests a test order, callers and project guidance. Both commands
read static links and optional test reports without running tests or editing the repository.
Demo opens a loopback server and needs no repository.
None of these commands requires a provider.

  --head COMMIT                Full local commit ID for check --base or scan, without edits
  --json                       Print the complete report as JSON (check, scan)
  --html review.html           Save an offline report to a new file (check, scan)
  --coverage FILE              Read LCOV, Cobertura, coverage.py JSON or Go results
  --test-coverage TEST=FILE    Link a report from one test file to its repository path
  --fail-on-gaps               Exit 1 for incomplete review evidence (check only)
  --help                       Show this help

Open the HTML file in your browser. Keep it private. The file contains
project paths and Git IDs. Use --html - to write HTML to standard output.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, ".", os.Args[1:], os.Stdout, os.Stderr)
	cancel()
	os.Exit(code)
}

func run(ctx context.Context, dir string, args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, help)
		return 0
	}
	fail := func(s string) int {
		fmt.Fprintln(errOut, "Argus · "+s)
		return 2
	}
	if args[0] == "demo" {
		if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			fmt.Fprint(out, help)
			return 0
		}
		if len(args) != 1 {
			return fail("Run argus demo without options.")
		}
		if err := serveDemo(ctx, out); err != nil {
			return fail(err.Error())
		}
		return 0
	}
	if args[0] != "check" && args[0] != "scan" {
		return fail("Choose check, scan or demo. Run argus --help for examples.")
	}
	options := flag.NewFlagSet(args[0], flag.ContinueOnError)
	options.SetOutput(io.Discard)
	asJSON := options.Bool("json", false, "")
	var reports []testcoverage.Input
	var invalidOption string
	addReport := func(test, name string) error {
		if name == "" || strings.HasPrefix(name, "-") {
			invalidOption = "coverage"
			if test != "" {
				invalidOption = "test-coverage"
			}
			return fmt.Errorf("expected a report filename")
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		reports = append(reports, testcoverage.Input{File: name, Test: test})
		return nil
	}
	options.Func("coverage", "", func(name string) error {
		return addReport("", name)
	})
	options.Func("test-coverage", "", func(spec string) error {
		test, name, ok := strings.Cut(spec, "=")
		if !ok || test == "" || strings.HasPrefix(test, "-") {
			invalidOption = "test-coverage"
			return fmt.Errorf("expected test=report")
		}
		return addReport(test, name)
	})
	var htmlFile string
	options.Func("html", "", func(s string) error {
		if htmlFile != "" || s == "" || (strings.HasPrefix(s, "-") && s != "-") {
			invalidOption = "html"
			return fmt.Errorf("expected one report filename")
		}
		htmlFile = s
		return nil
	})
	var staged, unstaged, worktree, failGaps, testsOnly bool
	var base, head, plan string
	options.Func("head", "", func(s string) error {
		if head != "" || s == "" || strings.HasPrefix(s, "-") {
			invalidOption = "head"
			return fmt.Errorf("expected one full commit ID")
		}
		head = s
		return nil
	})
	options.Func("base", "", func(s string) error {
		if base != "" || s == "" || strings.HasPrefix(s, "-") {
			invalidOption = "base"
			return fmt.Errorf("expected one local revision")
		}
		base = s
		return nil
	})
	options.BoolVar(&testsOnly, "tests", false, "")
	options.BoolVar(&staged, "staged", false, "")
	options.BoolVar(&worktree, "worktree", false, "")
	if args[0] == "check" {
		options.BoolVar(&unstaged, "unstaged", false, "")
		options.Func("plan", "", func(s string) error {
			if plan != "" || s == "" || strings.HasPrefix(s, "-") {
				invalidOption = "plan"
				return fmt.Errorf("expected one plan filename")
			}
			plan = s
			return nil
		})
		options.BoolVar(&failGaps, "fail-on-gaps", false, "")
	}
	err := options.Parse(args[1:])
	if err == flag.ErrHelp {
		fmt.Fprint(out, help)
		return 0
	}
	if err != nil || options.NArg() > 0 {
		// A missing final argument never invokes its validation callback.
		// Do not echo flag errors, which can contain local filenames.
		if invalidOption == "" && err != nil && options.NArg() == 0 {
			invalidOption = strings.TrimLeft(args[len(args)-1], "-")
		}
		switch invalidOption {
		case "head":
			return fail("Use --head once with a full local commit ID.")
		case "base":
			return fail("Choose one local branch or commit, such as --base main.")
		case "plan":
			return fail("Use --plan once with a saved fix plan, such as --plan plan.json.")
		case "test-coverage":
			return fail("Use --test-coverage with the tracked test path and its own report, such as tests/cart.test.js=cart.info.")
		case "coverage":
			return fail("Choose a file after --coverage, such as --coverage coverage.xml.")
		case "html":
			return fail("Check your options. Use --html with a new filename, such as --html review.html.")
		}
		return fail("Invalid options. Run argus --help for examples.")
	}
	if testsOnly && (*asJSON || htmlFile != "") {
		return fail("Use --tests for terminal output. HTML and JSON already include test suggestions.")
	}
	if *asJSON && htmlFile != "" {
		return fail("Choose one output format, --html or --json.")
	}
	scan := args[0] == "scan"
	if head != "" && (!scan && base == "" || staged || worktree || unstaged || plan != "") {
		return fail("Use --head with check --base or scan, without local edits or a fix plan.")
	}
	if plan != "" && (base != "" || staged || worktree || unstaged) {
		return fail("Use --plan on its own. It already includes later commits and tracked edits.")
	}
	if staged && worktree {
		return fail("Choose --staged for the next commit or --worktree for all tracked edits.")
	}
	if unstaged && (staged || worktree || base != "") {
		return fail("Use --unstaged on its own to see changes since staging.")
	}
	req := localcheck.Request{Dir: dir, Ref: base, Head: head, Coverage: reports, TestsOnly: testsOnly}
	switch {
	case scan || base != "":
		req.Scope = localcheck.Base
		if scan {
			req.Scope = localcheck.Scan
		}
		if staged {
			req.Local = localcheck.Index
		} else if worktree {
			req.Local = localcheck.Worktree
		}
	case staged:
		req.Scope = localcheck.Staged
	case unstaged:
		req.Scope = localcheck.Unstaged
	case plan != "":
		req.Scope = localcheck.FollowUp
		if !filepath.IsAbs(plan) {
			plan = filepath.Join(dir, plan)
		}
		req.Plan, err = localcheck.LoadPlan(plan)
		if err != nil {
			return fail(err.Error())
		}
	default:
		req.Scope = localcheck.Tracked
	}
	report, err := localcheck.Run(ctx, req)
	if err != nil {
		return fail(err.Error())
	}
	if *asJSON {
		err = json.NewEncoder(out).Encode(report)
	} else if htmlFile == "-" {
		err = writeHTML(out, report)
	} else if htmlFile != "" {
		if !filepath.IsAbs(htmlFile) {
			htmlFile = filepath.Join(dir, htmlFile)
		}
		if err := saveHTML(htmlFile, report); err != nil {
			return fail(err.Error())
		}
		_, err = fmt.Fprintln(out, "Saved the offline report. Open the HTML file in your browser.")
		if err == nil && failGaps && report.Gaps {
			_, err = fmt.Fprintln(out, "Review evidence is incomplete. Check the gaps in the report.")
		}
	} else {
		_, err = io.WriteString(out, renderText(report, testsOnly))
	}
	if err != nil {
		return fail("Could not write the report.")
	}
	if failGaps && report.Gaps {
		return 1
	}
	return 0
}
