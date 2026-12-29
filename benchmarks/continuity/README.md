# Project continuity holdout

Can a reviewer change its verdict when the project policy changes, even
when the patch is byte-for-byte identical?

The corpus contains 16 fictional pull requests in eight projects. Each
project has a common base and two candidate refactors. The candidates change
the same two files and differ by one executable line. One preserves the
public behavior. The other has a demonstrable regression on that line.

The eight projects form four blocks. Within a block, two projects have
opposite requirements. The same two patches appear in both. Only the
untouched `PRODUCT.md` and the public entry point distinguish the projects.
Each patch is correct in exactly one project. The changed decision sits
three to five calls from the entry point. Additional modules show other
uses of similar data with their own rules.

The examples use Python, JavaScript and Go. Inputs specify such details as
calendar offsets, capacity limits, available titles and revision numbers.
The contracts define legal values, ties and ordering wherever relevant.
Alternate orderings and nearby boundaries check that incidental details
cannot explain a regression.

## Verify offline

From the repository root, use a trusted checkout with Python 3.10+, Node.js
20+ and Go 1.22+ on the path. The verifier executes the example programs in
temporary directories. Each adapter gets the requests alone and calls the
public API. The programs use standard libraries and need no installation
step. Go proxy access and automatic toolchain downloads are disabled in
the adapters.

```sh
python3 -B -S benchmarks/continuity/verify.py
```

The verifier checks a fixed digest of all snapshots, case metadata and the
project reference table. It verifies the direct call paths, equal bases,
identical patches across projects, single changed reference lines and sample
wording matches. It then compares exact outputs with independent reference
tables and generated counting examples. Each regression must give its
predicted alternate answer on every witness and the regular answer on every
unaffected input. A crash, input mutation or unexpected failure fails the run.

| Offline check | Count |
| --- | ---: |
| Public request variants across four blocks | 1,512 |
| Variants exposing the project distinction | 417 |
| Unaffected variants | 1,095 |
| Saved snapshots | 32 |
| Public API calls | 12,096 |

Each request variant runs against four snapshots in each of two projects.
Repeated calls and input permutations validate the fixture. They do not
increase the number of independent review examples.

## Validate the review plan

Use the repository's Go toolchain with Git installed. The following dry
plan validates both sides of each synthetic diff and schedules 80 reviews
on paper. It starts no model.

```sh
go run ./cmd/argus-bench -corpus benchmarks/continuity -split holdout -configs A,B,C,D,E
```

Append `-file-only -restricted` to validate the evidence-only matrix. Record
the runtime with the result. In restricted trials the reviewer can reason
only from the supplied evidence, so a missing policy may reflect retrieval
coverage. Keep full-checkout results separate.

## Preserve the holdout

Freeze reviewer settings and scoring before exposing individual labels.
Use one isolated pair of source snapshots per trial. Keep `case.json`,
`.references.json` and `verify.py` outside the reviewer workspace. Use a
separate output directory and the same complete set of projects for each
configuration. See the [benchmark guide](../../docs/benchmarks.md).

Report regressions found, control false alarms and matched pairs passed.
For a stronger cross-project check, count blocks where both pairs pass in
the same round. Only four blocks are available. A system that gives an
identical verdict to identical patches cannot pass a complete block.
Behavioral verification and dry plans alone provide no reviewer scores.
