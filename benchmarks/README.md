# Test the reviewer

[Replay 91 public PRs](../docs/reviewbench.md) to see which known defects
Argus catches and which concerns developers raised. Check whether a report disappears
[after a real fix](../docs/reviewbench.md#does-a-finding-disappear-after-a-repair).

## Synthetic pull requests

The core suite has 24 original pull requests in Go, Python and JavaScript. Each of 12 pairs starts from a byte-identical base. One head preserves the required behavior and one introduces a regression. Both heads change the implementation. This lets us distinguish a reviewer that understands a change from one that objects to every refactor.

| Suite | Development pairs | Holdout pairs | What the cases exercise |
| --- | ---: | ---: | --- |
| Policy | 3 | 1 | Explicit consent, expiry boundaries, private annotations and precedence |
| Context | 3 | 1 | Scope, mutable aliases, signed capacity and event order across modules |
| Correctness | 2 | 2 | Arithmetic, tie-breaking, valid zeroes and two independent errors in a single pull request |

Each language has eight cases. The development split contains 16 cases with eight expected findings. The holdout split contains eight cases with five expected findings. One holdout pair checks whether a reviewer can report two independent problems on separate lines in different files. The exercises use small, in-memory objects and require no external data or services.

Five separate holdouts add 64 pull requests. [Challenge](challenge/README.md) exercises multi-file policy changes. [Self-review](selfreview/README.md) covers behavior a review service must preserve. [Constraints](constraints/README.md) makes the supported input domains explicit. [Continuity](continuity/README.md) pairs identical patches across projects with different requirements. [Ledger](ledger/README.md) tests administration across repositories, with 11 reference sites in eight matched pairs.

Select a holdout in the console or pass `-corpus benchmarks/<name> -split holdout` to the CLI. Report the sets separately. Run all 16 Continuity cases together to keep opposite-project blocks intact. Ledger supports any even case count from 2 through 16. Select all cases or use `-corpus benchmarks/ledger -split holdout -limit 0` for the full Ledger comparison.

## Check the ground truth

Use Git and the Go version listed in [go.mod](../go.mod). From the repository root, validate the manifests and their line ranges against temporary Git histories.

```sh
go test -count=1 ./benchmarks/fixtures ./internal/bench
```

Run the behavioral checks on a trusted checkout with Python 3.10+, Go 1.22+ and Node.js 20+. They use standard libraries. This command executes the example code locally in temporary directories. Review changes to snapshots and proofs before running it.

```sh
python3 benchmarks/fixtures/verify.py --split dev
python3 benchmarks/fixtures/verify.py
python3 benchmarks/challenge/verify.py
python3 benchmarks/selfreview/verify.py
python3 benchmarks/constraints/verify.py
python3 -B -S benchmarks/continuity/verify.py
python3 -I -B -S benchmarks/ledger/verify.py
```

Each pair has a shared reference test under [`.proofs/`](fixtures/.proofs/). The script checks the same inputs against both bases and both heads. The bases and the control must agree with the reference for every input. Each seeded regression must disagree on at least one input. A crash fails verification. A fraction such as `22/108` counts input mismatches for one seeded head. A passing run witnesses 13 regressions across 48 snapshots. These are fixture checks, separate from reviewer scores.

## Compare configurations

Follow [the benchmark guide](../docs/benchmarks.md) to run Sleipnir. Keep the same model, effort, pair selection and run limits across variants. Iterate on `dev`. Freeze configurations before looking at holdout results. Keep a record of the repository revision, case selection and any failed runs. Treat a pair as one related observation when comparing variants.

Watch both sides of a pair. A reviewer that flags both heads catches a defect and raises a false alarm. A silent reviewer passes the control and misses a defect. Incomplete runs need separate accounting. The location and text matchers can miss good paraphrases or accept a weak claim, so inspect disputed matches before changing the scoring rules. A few dozen synthetic reviews cannot establish production security coverage or a ranking against competing products.

## Stress-test context retrieval

The [position and path generator](variation/README.md) moves the same eight development pairs to new line numbers, paths or both. It verifies the outputs and adjusts the reference locations. These variants measure sensitivity to presentation. Count each family once when describing the independent examples.

The optional [context generator](fixtures/stress.py) varies two things independently. It can move relevant context behind up to 24 additional imports and add up to 64 disconnected modules with similar function names. It uses only the six development context cases. The changed files, expected findings and case IDs stay fixed. Each generated set is a separate corpus and needs its own benchmark output directory.

Start with a clean temporary directory. These commands run the behavioral checks locally and validate the benchmark plans offline.

```sh
work=$(mktemp -d)
for condition in 0-0 0-24 1-24 2-24 3-0 3-24 8-24 24-64
do
    python3 benchmarks/fixtures/stress.py "$work/$condition" \
        --hops "${condition%-*}" --distractors "${condition#*-}"
    go run ./cmd/argus-bench -corpus "$work/$condition" -split dev -configs B,D
    go run ./benchmarks/fixtures -corpus "$work/$condition" -repeat 5 > "$work/$condition.json"
done
```

Each corpus contains an extra `stress.json` outside the reviewed snapshots. Its `importChain` lists the expected files in import order. Start from the changed file and follow imports in Go or callers in JavaScript and Python. The `unrelated` array lists modules outside that path. The generator checks every transformed snapshot against the reference tests, including the exact mismatch count for each regression.

The last command in the loop emits JSON diagnostics from the real code mapper without starting a model. In each row, compare `map_edges` from the baseline report and `prompt_edges` from the bounded impact context against `chain_edges`. Each directed dependency counts once. Check `unrelated_in_prompt` for stray modules, `warm_reused` against `base_files` for cache reuse, and `head_parsed` for the work on the changed file. The diagnostic also checks that both cache modes produce identical prompt text.

Timings are per-case medians in microseconds. Both modes process the same synthetic diff and alternate order. Rebuild forces the baseline to be parsed again. Reuse starts with the same commit already mapped. File system and operating system caches can be warm in either mode. Measure on the target machine before drawing latency conclusions.

For a live experiment, compare B and D at fixed model, effort, depth and team size using [the benchmark guide](../docs/benchmarks.md). D supplies impact context. Compare detection, false alarms, completion, duration and cost against the unmodified context suite. The generated sets reuse the same underlying cases. Count them as sensitivity tests, keeping their results separate from the held-out score.

### Offline graph measurements

Each row sums the six pull requests for a single condition. In this run every warm pass parsed one changed file per pull request. The paths are simple chains. Repositories with branching imports, generated code or dynamic dependencies can behave differently. The counts measure the evidence supplied to a review. Evaluating a model’s diagnosis requires separate live runs.

| Added imports | Disconnected files | Known edges | In map | In prompt | Stray paths | Base files reused |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 0 | 0 | 6 | 6 | 6 | 0 | 22/22 |
| 0 | 24 | 6 | 6 | 6 | 0 | 166/166 |
| 1 | 24 | 12 | 12 | 12 | 0 | 172/172 |
| 2 | 24 | 18 | 18 | 18 | 0 | 178/178 |
| 3 | 0 | 24 | 24 | 24 | 0 | 40/40 |
| 3 | 24 | 24 | 24 | 24 | 0 | 184/184 |
| 8 | 24 | 54 | 54 | 54 | 0 | 214/214 |
| 24 | 64 | 150 | 150 | 150 | 0 | 550/550 |

## Add a case

1. Create two neutral IDs under `fixtures/`. Each directory contains `base/` and `head/` snapshots plus `case.json`. The harness creates a fresh Git history from the two snapshots. The manifest, reference tests and repository history stay outside the review.
2. Give both cases the same `pair`, `suite`, `split`, `language`, `title` and base contents. Change each head. Keep the intended contract visible in the toy program and remove clues about the expected result.
3. Set `expected` to `[]` on the control. For each regression, record a relative head path, inclusive one-based changed line range, category, Go regular expression and short explanation. Target the changed code that introduces the problem. Choose independent category names within a case. See [a regression](fixtures/amber-23/case.json) and [its control](fixtures/amber-61/case.json).
4. Add a proof named for the pair. It prints a JSON object mapping each category to an array of two integers, the total inputs checked and the inputs that violate the contract. Check each problem independently in cases with multiple findings.
5. Run both checks above. Keep related variants in the same split. If holdout examples influence prompt or scoring changes, move them to development and add fresh pairs for the next comparison.
