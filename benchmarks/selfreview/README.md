# Argus self-review holdout

This corpus asks the reviewer to check changes to Argus itself. It contains six matched pairs of synthetic Go pull requests. The bases use focused extracts from Argus revision [`0b66e01`](https://github.com/anemos-labs/argus/commit/0b66e01f0d2daf1f9cef0d4a1870813ead131f0a). Each head introduces a two-file refactor. One version preserves the documented behavior, and the other changes one executable line in the new helper.

| Family | Case IDs | Contract | Checks | Witnesses |
| --- | --- | --- | ---: | ---: |
| Worker allocation | `arc-26`, `arc-71` | Distribute a team across the ordered roster and report each requested count | 229 | 131 |
| Queue turns | `brass-47`, `brass-83` | Rotate installations and select the oldest runnable job within a lane | 10 | 5 |
| Inline scoring | `copper-15`, `copper-78` | Match reports to references one-to-one and account for extra reports | 11 | 4 |
| Review evidence | `fern-32`, `fern-58` | Count the latest vote per worker and apply the result to display decisions | 10 | 5 |
| Evaluation statistics | `iris-45`, `iris-68` | Count complete families across repeats and retries | 364 | 297 |
| Path ranking | `shore-12`, `shore-69` | Rank literal matches and case-insensitive substrings, then select neighbors | 9 | 5 |

A witness is an input that distinguishes the seeded head from its control. The reference run exercised 633 inputs across four snapshots per family, or 2,532 executions. Of those inputs, 447 expose one of the six deliberately introduced regressions. The other 186 check behavior that should stay unchanged on both heads.

## Validate offline

From the repository root with Git and Go 1.26.10 installed, run the static checks and validate the held-out matrix. These checks use the saved snapshots even in shallow checkouts.

```sh
go test -race -count=1 ./benchmarks/selfreview
go run ./cmd/argus-bench -corpus benchmarks/selfreview -split holdout -configs A,B,C,D
```

The Go test checks the saved case digests, synthetic Git histories, evidence anchors and code-map links between the changed files. The second command validates 48 planned reviews. Neither command starts a model. Follow [the benchmark guide](../../docs/benchmarks.md) for live runs. Freeze the settings before using the holdout and give this corpus its own output directory.

The optional reference check requires Python 3.10+ and executes the saved Go examples locally. Run it on a trusted checkout.

```sh
python3 benchmarks/selfreview/verify.py
```

The verifier copies each snapshot into a temporary module and adds the [reference tests](.checks/) there. It checks all legal team sizes and roster lengths, every sequence of up to five observations with three possible states, and hand-authored cases for votes, dispatch, matching and path lookup. The control and both bases must pass every check. For a witness, the affected head must produce the exact alternate result. Build errors, crashes and unexpected answers fail verification.

## Reproduce the source extracts

The [generator](generate.py) reads 21 tracked blobs directly from the local Git object database at `0b66e01f0d2daf1f9cef0d4a1870813ead131f0a`. It disables lazy fetches and Git network transports. The [provenance manifest](provenance.json) records the source and generated case digests. The generator compares against the saved cases by default. It can also produce a fresh independent copy.

```sh
python3 benchmarks/selfreview/generate.py
work=$(mktemp -d)
python3 benchmarks/selfreview/generate.py --output "$work/selfreview"
```

Regeneration requires the pinned Git objects and `gofmt`. A checkout missing that revision can still run the saved examples and dry plan.

The extracts retain the selected calculations and callers. Some structs contain just the referenced fields. The path search takes an already resolved in-memory map. The queue observations use explicit worker states, avoiding scheduler timing. The synthetic Git histories contain only Go source, `go.mod` and the shared `CONTRACT.md`. Labels, reference tests and provenance remain outside both commits.

These cases measure six specific functional contracts. The original revision serves as source material. All six changes under evaluation were written for this benchmark. The offline checks establish fixture behavior. Reviewer accuracy and cost require completed model trials.
