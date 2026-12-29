// Command argus-compare analyzes frozen, disjoint synthetic studies offline.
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

	"github.com/anemos-labs/argus/internal/benchmeta"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "argus-compare:", err)
		os.Exit(1)
	}
}

const usage = "Usage: argus-compare [-json] OUTPUT_DIR_1 OUTPUT_DIR_2 [...]\n" +
	"Compare 2 to 8 disjoint synthetic corpora with the same co-run configurations.\n" +
	"Reads only results.json. Prints Markdown by default. No model calls or writes.\n"

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("argus-compare", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // never echo unrecognized input
	asJSON := flags.Bool("json", false, "emit JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(stdout, usage)
			return err
		}
		_, _ = io.WriteString(stderr, usage)
		return errors.New("invalid arguments")
	}
	r, err := benchmeta.Compare(ctx, flags.Args()...)
	if err != nil && !errors.Is(err, benchmeta.ErrIncomplete) {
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
		return errors.New("cannot write comparison report")
	}
	return err
}
