// Emit an empty evaluation plan in the current wire format for the embedded
// browser test. Preview reads only the repository's synthetic fixtures.
package main

import (
	"encoding/json"
	"flag"
	"os"

	"github.com/anemos-labs/argus/internal/bench"
)

func main() {
	challenge := flag.Bool("challenge", false, "preview the evidence-only challenge holdout")
	flag.Parse()
	options := bench.Defaults()
	options.Configs = "A,B,C,D,E"
	options.FileOnly = true
	options.Limit = 2
	if *challenge {
		options.Corpus = "benchmarks/challenge"
		options.Restricted = true
		options.Split = "holdout"
		options.Limit = 12
	}
	summary, err := bench.Preview(options)
	if err != nil {
		panic(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(summary); err != nil {
		panic(err)
	}
}
