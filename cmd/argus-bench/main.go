// Command argus-bench compares Argus review settings on synthetic PRs.
// Without -live it never starts a reviewer.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/anemos-labs/argus/internal/bench"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "argus-bench:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	o := bench.Defaults()
	f := flag.NewFlagSet("argus-bench", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {
		fmt.Fprint(stderr, "Usage: argus-bench [flags]\n\nBy default validates synthetic PRs without starting a model.\n")
		f.PrintDefaults()
	}
	compare := f.String("compare", "", "compare a baseline output directory against -out using saved counters only")
	asJSON := f.Bool("json", false, "print a comparison as JSON instead of Markdown")
	f.StringVar(&o.Corpus, "corpus", o.Corpus, "directory containing synthetic case pairs")
	f.StringVar(&o.Out, "out", o.Out, "dedicated output and resume directory")
	f.StringVar(&o.Work, "work", "", "temporary job parent, visible at the same path to Docker when used")
	f.BoolVar(&o.Restricted, "restricted", false, "review supplied evidence in an empty worker workspace, requires -file-only")
	f.BoolVar(&o.FileOnly, "file-only", false, "use the packaged file-only worker for all selected configurations, with no Docker image")
	f.StringVar(&o.Binary, "sleipnir", o.Binary, "trusted Sleipnir binary, fixed to /usr/local/bin/sleipnir in file-only mode")
	f.StringVar(&o.ChatGPTFile, "chatgpt-file", "", "absolute path to the dedicated login (REVIEWER_CHATGPT_FILE)")
	f.StringVar(&o.Image, "image", o.Image, "tagged or digest-pinned sandbox image, default selected by language")
	f.StringVar(&o.Split, "split", o.Split, "dev, holdout, or all")
	f.StringVar(&o.Suite, "suite", o.Suite, "one benchmark suite, default all")
	f.StringVar(&o.Cases, "cases", o.Cases, "comma-separated case IDs within the selected split and suite")
	f.StringVar(&o.Configs, "configs", o.Configs, "A survey, B standard, C deep, D standard with impact map, E standard independent panel with map, F panel with calibrated wording, G panel with balanced map, H panel with both")
	f.IntVar(&o.Repeat, "repeat", o.Repeat, "independent rounds on every case (1..20)")
	f.IntVar(&o.Limit, "limit", o.Limit, "maximum cases, zero for all, use even counts to include both twins")
	f.IntVar(&o.MaxNewTrials, "max-new-trials", o.MaxNewTrials, "maximum new review attempts this invocation, including retries (0 for no extra cap)")
	f.IntVar(&o.Parallel, "parallel", o.Parallel, "concurrent review jobs (1..3), each with 8 workers and a coordinator")
	f.IntVar(&o.StopAfterFailures, "stop-after-failures", o.StopAfterFailures, "stop starting jobs after this many consecutive failures")
	f.DurationVar(&o.Timeout, "timeout", o.Timeout, "per-trial timeout")
	f.DurationVar(&o.WallTimeout, "wall-timeout", o.WallTimeout, "overall wall timeout")
	f.Float64Var(&o.BudgetUSD, "budget-usd", o.BudgetUSD, "Sleipnir per-run spend setting. Plan usage is bounded by time")
	f.BoolVar(&o.Live, "live", false, "run or resume reviews on the dedicated ChatGPT plan")
	f.BoolVar(&o.Report, "report", false, "regenerate reports from counters only")
	f.BoolVar(&o.RetryFailed, "retry-failed", false, "retry failed trials once on this invocation (3 total attempts maximum)")
	f.Float64Var(&o.Gate.MinPrecision, "min-precision", o.Gate.MinPrecision, "minimum precision in every arm (0..1, -1 disables)")
	f.Float64Var(&o.Gate.MinRecall, "min-recall", o.Gate.MinRecall, "minimum recall in every arm (0..1, -1 disables)")
	f.Float64Var(&o.Gate.MinF1, "min-f1", o.Gate.MinF1, "minimum F1 in every arm (0..1, -1 disables)")
	f.Float64Var(&o.Gate.MaxControlFPR, "max-control-fpr", o.Gate.MaxControlFPR, "maximum false-alarm fraction on controls (0..1, -1 disables)")
	f.Float64Var(&o.Gate.MinTwinPass, "min-twin-pass", o.Gate.MinTwinPass, "minimum twin pass fraction in every arm (0..1, -1 disables)")
	f.Float64Var(&o.Gate.MaxP95Seconds, "max-p95-seconds", o.Gate.MaxP95Seconds, "maximum p95 latency in seconds per arm (-1 disables)")
	f.Float64Var(&o.Gate.MaxTokensPerCompletion, "max-tokens-per-completion", o.Gate.MaxTokensPerCompletion, "maximum mean tokens per completed review including failed attempts (-1 disables)")
	f.IntVar(&o.Gate.MaxRetries, "max-retries", o.Gate.MaxRetries, "maximum retries across the whole matrix (-1 disables)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *compare != "" {
		var mixed bool
		f.Visit(func(flag *flag.Flag) {
			if flag.Name != "compare" && flag.Name != "out" && flag.Name != "json" {
				mixed = true
			}
		})
		if mixed {
			return errors.New("-compare accepts only -out and optional -json")
		}
		history, err := bench.Compare(ctx, *compare, o.Out)
		if err != nil {
			return err
		}
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			err = enc.Encode(history)
		} else {
			_, err = io.WriteString(stdout, history.Markdown())
		}
		if err != nil {
			return err
		}
		if !history.Compatible {
			return bench.ErrIncompatible
		}
		return nil
	}
	if *asJSON {
		return errors.New("-json requires -compare")
	}
	if o.Live && o.ChatGPTFile == "" {
		o.ChatGPTFile = os.Getenv("REVIEWER_CHATGPT_FILE")
	}
	if o.Live && o.Work == "" {
		o.Work = os.Getenv("REVIEWER_WORK")
	}
	_, err := bench.Run(ctx, o, stdout)
	return err
}
