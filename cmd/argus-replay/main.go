// Command argus-replay evaluates a single frozen public change locally.
// Only -live can start a reviewer. No result is posted to the source PR.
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
	"strings"
	"syscall"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "argus-replay:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var o review.ReplayOptions
	f := flag.NewFlagSet("argus-replay", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Usage = func() {
		fmt.Fprintln(stderr, "Usage: argus-replay -repo DIR -base SHA -head SHA [flags]\nPlan a public benchmark change offline. Live trials require the packaged file-only worker.")
		f.SetOutput(stderr)
		f.PrintDefaults()
		f.SetOutput(io.Discard)
	}
	f.StringVar(&o.Dir, "repo", "", "fresh standalone clone with HEAD pinned, no working files required")
	f.StringVar(&o.Base, "base", "", "full pre-change Git commit ID")
	f.StringVar(&o.Head, "head", "", "full post-change Git commit ID")
	f.StringVar(&o.Context, "context", "repository", "repository or diff")
	f.StringVar(&o.Depth, "depth", "deep", "deep or standard")
	f.IntVar(&o.Team, "team", 32, "total concurrent worker slots, up to eight readers per file")
	models := f.String("models", "", "comma-separated Heimdallm model IDs, required with -live")
	f.DurationVar(&o.Timeout, "timeout", 10*time.Minute, "time limit for this case")
	f.Float64Var(&o.Budget, "budget-usd", 5, "per-case provider budget in USD")
	f.BoolVar(&o.Live, "live", false, "send screened public code to the configured provider")
	f.BoolVar(&o.Claims, "claims", false, "also export local issue descriptions for judging, may contain code")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errors.New("invalid arguments, see -help")
	}
	if f.NArg() != 0 || o.Dir == "" || o.Head == "" || o.Base == "" {
		return errors.New("supply -repo, -base and -head without positional arguments")
	}
	if *models != "" {
		o.Models = strings.Split(*models, ",")
	}
	res, err := review.Replay(ctx, o)
	if res.Status != "" {
		if writeErr := json.NewEncoder(stdout).Encode(res); writeErr != nil {
			return writeErr
		}
	}
	return err
}
