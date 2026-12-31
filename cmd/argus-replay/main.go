// Command argus-replay evaluates a single frozen public change locally.
// Only -live can start a reviewer. No result is posted to the source PR.
package main

import (
	"context"
	"crypto/sha256"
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

	"github.com/anemos-labs/argus/internal/harness"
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

// Overlays can change a prompt without changing the Git revision. Identify
// the replay and reviewer binaries before spending credits.
func buildID(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type result struct {
	review.ReplayResult
	Protocol string        `json:"protocol"`
	Binary   string        `json:"binarySha256"`
	Worker   string        `json:"workerSha256,omitempty"`
	Timeout  time.Duration `json:"timeoutNs"`
	Budget   float64       `json:"budgetUsd"`
	Export   bool          `json:"claimsEnabled"`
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
	binary, err := os.Executable()
	if err != nil {
		return errors.New("cannot locate this replay build")
	}
	digest, err := buildID(binary)
	if err != nil {
		return errors.New("cannot identify this replay build")
	}
	var worker string
	if o.Live {
		worker, err = buildID(harness.FileOnlyBinary)
		if err != nil {
			return errors.New("live replay needs the packaged file-only worker")
		}
	}
	res, err := review.Replay(ctx, o)
	if res.Status != "" {
		record := result{ReplayResult: res, Protocol: "argus-replay/v2", Binary: digest, Worker: worker,
			Timeout: o.Timeout, Budget: o.Budget, Export: o.Claims}
		if writeErr := json.NewEncoder(stdout).Encode(record); writeErr != nil {
			return writeErr
		}
	}
	return err
}
