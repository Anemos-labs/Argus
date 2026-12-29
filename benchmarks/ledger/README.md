# Ledger holdout

Ledger tests pull request reviews of fictional tools for administering many
repositories. The examples cover layered settings, approval journals, saved
versions, reminders, history windows, delivery counters and portfolio reports.
They use only in-memory records.

Eight independent families provide **16 pull requests**. Each family has a
common base, an unchanged public contract and two implementations of the
same refactor. Both candidates edit the same two or three files. One preserves
the contract. Five affected heads contain one regression each and three
contain two regressions each, for **11 reference sites** in total. Six PRs
use Python, six use JavaScript and four use Go.

## Keep the assessment blind

Freeze the review configurations and scoring rules before inspecting
individual labels. The case and family identifiers are opaque. The position
of the affected twin in alphabetical order is balanced across families.

Use the benchmark runner to expose only a single pair of base and head
snapshots to each review. The product contract is part of the project.
Manifests, references, proofs and intermediate combinations stay outside
the review. Run all 16 cases with the same settings and report the runtime.
Keep evaluation results separate from the development corpus.

With Git and the repository's Go toolchain installed, the following command
checks all reference locations against synthetic diffs and validates 64
planned reviews. It starts no model.

```sh
go run ./cmd/argus-bench -corpus benchmarks/ledger -split holdout -configs E,F,G,H
```

Append `-file-only -restricted` to check the evidence-only plan. In that
runtime reviewers depend on which files reach the evidence package. See the
[benchmark guide](../../docs/benchmarks.md) for recording separate trials.

## Reproduce the behavioral evidence

Run the verifier on a trusted checkout with Python 3.10+, Node.js 20+
and Go 1.22+ on the path. It executes the synthetic programs locally in
temporary directories. The adapters accept requests alone, use standard
libraries, and disable Go module and toolchain downloads.

```sh
python3 -I -B -S benchmarks/ledger/verify.py
```

The verifier checks a fixed digest of the source snapshots, case metadata,
reference tables and oracle code. Each reference must identify one executable
line that differs between the two candidate implementations and intersects
both patches. The scorer patterns are checked against sample paraphrases,
unrelated comments and any other diagnosis for the same PR.

Hand-written input and output examples check the independent contract
functions. The verifier then enumerates every combination **within the
bounded grids below**. These grids cover selected parts of the legal domains.
They include repeated observations and order permutations.

| Public operation | Direct examples | Grid requests | Enumerated input dimensions |
| --- | ---: | ---: | --- |
| Settings card | 4 | 324 | Two intervals and two layouts at three layers, with inheritance available in each narrower field |
| Approval checklist | 5 | 8,721 | Event sequences through length three over 16 actor, origin, edition and response combinations, with both storage orders for longer sequences |
| Reminder queue | 5 | 2,048 | All subsets of nine receipts, two due-day settings and two evidence orders |
| Rollback preview | 4 | 216 | Every target in histories of length one to three, pairs of organization values and three choices for each override |
| History window | 4 | 6,096 | Five records in four possible states, three limits and both orders when at least two records exist |
| Counter report | 4 | 800 | Sequences through length three over seven delivery records and two repository selections |
| Weekly schedule | 7 | 15,120 | Every half-hour slot in a week, three offsets, five weekday sets and three window shapes |
| Portfolio digest | 5 | 3,136 | Two repositories, each pause flag, totals from zero through six and every legal completion count |
| **Total** | **38** | **36,461** | |

Both bases and the clean head must match every required public result.
The affected head must produce its exact predicted alternative, including
the normal output for unaffected inputs. Crashes, changed requests and
unrelated errors fail verification.

For each two-site change, the verifier creates two additional versions in
memory. Each keeps one affected line and restores the other line from the
clean refactor. Every diagnosis must have at least two inputs that isolate
it. Each two-site change must have an input that distinguishes **all four**
combinations. These six temporary versions are excluded from the review plan.

## Interpreting the counts

The local check ran **167,994 public calls** across 32 saved snapshots and
six temporary versions. Among 36,499 direct and generated probes, 5,358
distinguished the affected head from the control and 30,924 produced the
same output under every combination. On the remaining 217 probes a single
edit in isolation changed the output while both edits together produced
the required result. This masking is why the individual edits are checked
separately. There were 363 probes with four distinct outputs.

For review results, compare detection at each reference, false alarms on
the eight clean controls, and the number of complete pairs passed. Treat
the two labels on one PR as related observations. The many calls establish
fixture behavior. The assessment still has eight independent families and
requires actual trial results to measure reviewer quality.
