// Command argus previews Git changes and scans a local repository without
// starting a service or contacting a model.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/anemos-labs/argus/internal/localcheck"
)

const help = `Argus  ·  Local review tools

  argus check                  Staged and unstaged edits to tracked files
  argus check --staged         Changes ready to commit
  argus check --unstaged       Edits since staging
  argus check --base main      Commits on this branch since it split from main
  argus scan                   Maintenance checks on the entire HEAD revision

Run from any directory in a Git worktree. New files enter scope after git add.
Checks use static links and the Argus review planner. No provider or server
is required. Argus does not execute tests or change the repository.

  --json                       Print the complete report as JSON
  --fail-on-gaps               Exit 1 for incomplete review evidence (check only)
  --help                       Show this help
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
	if args[0] != "check" && args[0] != "scan" {
		return fail("Choose check or scan. Run argus --help for examples.")
	}
	options := flag.NewFlagSet(args[0], flag.ContinueOnError)
	options.SetOutput(io.Discard)
	asJSON := options.Bool("json", false, "")
	var staged, unstaged, failGaps bool
	var base string
	if args[0] == "check" {
		options.BoolVar(&staged, "staged", false, "")
		options.BoolVar(&unstaged, "unstaged", false, "")
		options.StringVar(&base, "base", "", "")
		options.BoolVar(&failGaps, "fail-on-gaps", false, "")
	}
	err := options.Parse(args[1:])
	if err == flag.ErrHelp {
		fmt.Fprint(out, help)
		return 0
	}
	if err != nil || options.NArg() > 0 {
		return fail("Invalid options. Run argus --help for examples.")
	}
	req := localcheck.Request{Dir: dir, Scope: localcheck.Tracked}
	var selected int
	options.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "base":
			selected++
			req.Scope, req.Ref = localcheck.Base, base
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
		return fail("Choose one scope from --staged, --unstaged or --base.")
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
	} else {
		_, err = io.WriteString(out, render(report))
	}
	if err != nil {
		return fail("Could not write the report.")
	}
	if failGaps && report.Gaps {
		return 1
	}
	return 0
}
