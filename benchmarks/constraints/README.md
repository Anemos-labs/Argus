# Domain contracts

This separate correctness holdout contains eight synthetic pull requests in
four matched pairs. Each pair has the same base, title and written contract.
Both heads refactor one helper. A single executable line distinguishes the
two heads. One preserves every supported result and one changes a result the
caller relies on.

The input bounds matter. For example, a four-point gap between successive
vote counts is enough to separate all possible booth numbers from 0 through
3. Fractional votes could invalidate that argument, but the ballot board
admits only plain integers. A reviewer can use equal integer votes to check
the required tie order.

| Cases | Language | Supported values | Inputs | Inputs exposing the regression |
| --- | --- | --- | ---: | ---: |
| `aster-21`, `aster-58` | Python | Up to four distinct booths, each with 0–5 votes, in any order | 36,745 | 24,840 |
| `cove-32`, `cove-79` | JavaScript | Integer prices of 0–127 cents and integer rates of 0–100 percent | 12,928 | 328 |
| `larch-17`, `larch-64` | JavaScript | Up to four rows, each with bin code `"2"`, `"10"` or `"A"` and 0–2 units | 7,381 | 4,536 |
| `torch-26`, `torch-81` | Python | Every signed four-bit level and step, including −8 | 256 | 45 |

## Validate locally

Run these commands from the repository root with Git and the Go version in
[go.mod](../../go.mod). The test builds temporary Git histories and checks
that each changed helper leads to its unchanged caller in the code map.
Only the caller, helper and `CONTRACT.md` enter each review. The dry run
validates 40 planned reviews across five configurations without starting
a model.

```sh
go test -race -count=1 ./benchmarks/constraints
go run ./cmd/argus-bench -split holdout -corpus benchmarks/constraints -configs A,B,C,D,E
```

The [behavioral verifier](verify.py) executes fixture code locally in
temporary directories. Run it only on a trusted checkout with Python 3.10+
and Node.js 20+. It uses their standard libraries.

```sh
python3 -B benchmarks/constraints/verify.py
```

The verifier enumerates all 57,310 supported input combinations. Independent
references use vote buckets, decimal rounding, a list of first appearances
and distances to physical LEDs. Each input goes to both bases and both heads
through their public functions, for 229,240 calls in total. Both bases and
the control must agree with every reference answer. A seeded head must
produce the predicted incorrect answer on each affected input and preserve
every other answer. The verifier also checks that input records retain their
values after the calls.

## Interpret a comparison

Freeze settings and scoring rules before using this holdout. Keep the
paired reviews together and report their results separately from the
[original corpus](../README.md). Count four distinct regressions and four
clean controls. A complaint that requires unsupported input cannot establish
a regression under the stated contract. Record incomplete runs separately.

The exhaustive call counts describe fixture coverage. Measuring reviewer
quality requires actual reviews under the [benchmark protocol](../../docs/benchmarks.md).
Keep prompt tuning on development cases. If these examples influence future
tuning, use fresh holdout pairs for the next comparison.
