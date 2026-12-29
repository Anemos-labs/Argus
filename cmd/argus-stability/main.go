// Command argus-stability compares frozen development variations offline.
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

const usage = "Usage: argus-stability [-json] ORIGINAL VARIANT [VARIANT ...]\n" +
	"Read results.json from 2 to 8 dev output directories with matching E–H panels.\n" +
	"Use the original first, followed by ordered variations. Output defaults to Markdown.\n"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "argus-stability:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("argus-stability", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "emit JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(stdout, usage)
			return err
		}
		_, _ = io.WriteString(stderr, usage)
		return errors.New("invalid arguments")
	}
	r, err := bench.Stability(ctx, flags.Args()...)
	if err != nil && !errors.Is(err, bench.ErrStabilityIncomplete) {
		return err
	}
	var writeErr error
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		writeErr = enc.Encode(r)
	} else {
		_, writeErr = io.WriteString(stdout, r.Markdown())
	}
	if writeErr != nil {
		return errors.New("cannot write stability report")
	}
	return err
}
