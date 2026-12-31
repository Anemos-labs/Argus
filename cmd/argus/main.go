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
	"strconv"
	"strings"
	"syscall"

	"github.com/anemos-labs/argus/internal/localcheck"
	"github.com/anemos-labs/argus/internal/testcoverage"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, ".", os.Args[1:], os.Stdout, os.Stderr)
	cancel()
	os.Exit(code)
}

func run(ctx context.Context, dir string, args []string, out, errOut io.Writer) int {
	fail := func(s string) int {
		fmt.Fprintln(errOut, "Argus · "+s)
		return 2
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		text := overview
		if len(args) > 1 {
			text = commandHelp(args[1])
			if len(args) != 2 || text == "" {
				return fail("Choose argus help check, argus help scan or argus help demo.")
			}
		}
		fmt.Fprint(out, text)
		return 0
	}
	if args[0] == "demo" {
		if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			fmt.Fprint(out, commandHelp(args[0]))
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
	asTask := options.Bool("task", false, "")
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
	var staged, unstaged, worktree, failGaps bool
	var tests testDisplay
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
	// Retain bare --tests and boolean flag values for existing scripts.
	options.BoolFunc("tests", "", func(s string) error {
		if s == "first" && args[0] == "check" {
			tests = firstTests
			return nil
		}
		all, err := strconv.ParseBool(s)
		if err != nil {
			invalidOption = "tests"
			return fmt.Errorf("invalid test view")
		}
		tests = summaryTests
		if all {
			tests = allTests
		}
		return nil
	})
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
		fmt.Fprint(out, commandHelp(args[0]))
		return 0
	}
	if err != nil || options.NArg() > 0 {
		// A missing final argument never invokes its validation callback.
		// Do not echo flag errors, which can contain local filenames.
		if err == nil {
			return fail("Use --base to compare with a branch, such as argus " + args[0] + " --base main. For options, run argus " + args[0] + " --help.")
		}
		if invalidOption == "" {
			// A malformed or missing flag stops parsing before the remaining
			// arguments. Use its name only to choose a fixed example below.
			bad := args[len(args)-options.NArg()-1]
			name, _, _ := strings.Cut(bad, "=")
			invalidOption = strings.TrimLeft(name, "-")
		}
		return fail(optionAdvice(args[0], invalidOption))
	}
	testsOnly := tests != summaryTests
	if *asTask && (testsOnly || *asJSON || htmlFile != "") {
		return fail("Use --task on its own as the output format. Leave out --tests, --json and --html.")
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
	if *asTask {
		tasks := prepareTasks(report)
		report.Gaps = report.Gaps || tasks.Omitted > 0
		err = tasks.write(out, report.Gaps)
	} else if *asJSON {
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
		_, err = io.WriteString(out, renderText(report, tests))
	}
	if err != nil {
		return fail("Could not write the report.")
	}
	if failGaps && report.Gaps {
		return 1
	}
	return 0
}
