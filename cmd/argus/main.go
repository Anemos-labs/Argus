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
  argus check --tests          Which tests to run first and which files to check by hand
  argus check --staged         Changes ready to commit
  argus check --unstaged       Edits since staging
  argus check --base main      Commits on this branch since it split from main
  argus check --base B --head H
                               PR changes at commit H since it split from B
  argus check --plan plan.json Follow selected findings from a saved fix plan
  argus scan                   Maintenance checks on the entire HEAD revision
  argus scan --tests           Where to check or extend tests first
  argus scan --base main       Compare the full scan with the branch point
  argus scan --head H          Scan commit H without checking it out
  argus demo                   Explore a sample review in your browser

Run check and scan in a Git worktree. New files enter scope after git add.
Check suggests a test order, callers and project guidance. Both commands
read static links and optional test reports without running tests or editing the repository.
Demo opens a loopback server and needs no repository.
None of these commands requires a provider.

  --head COMMIT                Full local commit ID (check --base or scan)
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
	var staged, unstaged, failGaps, testsOnly bool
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
	if args[0] == "check" {
		options.BoolVar(&staged, "staged", false, "")
		options.BoolVar(&unstaged, "unstaged", false, "")
		options.StringVar(&plan, "plan", "", "")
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
	req := localcheck.Request{Dir: dir, Scope: localcheck.Tracked, Coverage: reports, TestsOnly: testsOnly}
	var selected int
	options.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "base":
			selected++
			req.Scope, req.Ref = localcheck.Base, base
		case "plan":
			selected++
			req.Scope = localcheck.FollowUp
		case "staged":
			if staged {
				selected++
				req.Scope = localcheck.Staged
			}
		case "unstaged":
			if unstaged {
				selected++
				req.Scope = localcheck.Unstaged
			}
		}
	})
	if selected > 1 {
		return fail("Choose one scope from --staged, --unstaged, --base or --plan.")
	}
	if head != "" && args[0] == "check" && req.Scope != localcheck.Base {
		return fail("Use --head with check --base or scan to inspect a committed revision.")
	}
	req.Head = head
	if req.Scope == localcheck.FollowUp {
		if !filepath.IsAbs(plan) {
			plan = filepath.Join(dir, plan)
		}
		req.Plan, err = localcheck.LoadPlan(plan)
		if err != nil {
			return fail(err.Error())
		}
	}
	if args[0] == "scan" {
		req.Scope = localcheck.Scan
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
