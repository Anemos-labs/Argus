# Replay a pull request against a moving target

The [map replay suite](../tests/mapproof) checks whether [repository maps](codemap.md) keep the right callers, tests and supporting links when the base changes. It builds temporary Git histories from declared relationships and scores the structured report and serialized review context separately. It needs only Go and Git. It never fetches another repository, runs generated code or calls a model.

Run from the repository root.

```sh
go test -v -count=1 ./tests/mapproof
go test -race -count=2 ./tests/mapproof
go test -run '^$' -bench '^BenchmarkMap(Lifecycle|Prompt)$' -benchmem -count=5 -benchtime=1s ./tests/mapproof
```

## What the replay checks

The main history has 811 files. A six-file PR targets `release/ledger` while `main` evolves separately. Three unobserved pushes rename modules, replace an old consumer and test, and reroute imports. The same PR still changes six paths, but its expected callers fall from 51 to 45. Reconciling the new target parsed 35 records and reused 776. A separate PR moves a module, drops a consumer and adds a new consumer and test in each language. Its 37 changed paths need only 20 new overlay parses.

The 18 scored comparisons include a rebase, a different region with matching names, a switch to the divergent default branch, six seeded graph variations and six single-language changes. A TypeScript component and spec consume a JavaScript module. The seeded groups use 36 deterministic dependency graphs with shared and independent branches. Each graph uses the PCG seeds `7193` and `500 + 11 × group + language index`, with zero-based indices in table order.

Each comparison runs against the prior snapshot, the matching snapshot and a forced rebuild. Reports must agree after accounting for parsed and reused counts. Review contexts must match byte for byte at all three budgets. Replaying the old PR after the side branches and three overlapping requests sharing one cache are extra checks excluded from the scores. A separate test exercises isolated installation IDs, a reused repository name with a new ID, a rename with a stable ID and a stale lookup.

A separate deletion and repair test removes six modules while leaving every consumer untouched. The removal needs the old links. Restoring the files in the next PR needs newly resolved imports from unchanged files. Both directions found the same 45 callers and 19 tests. Cache lookups matched the trusted target throughout.

## How results are scored

The expected graph comes from the fixture plan before source generation. The checker verifies each fork point with Git, applies the fork-to-head path delta to the current target, and follows each candidate consumer toward changed files for up to three hops. It considers declared links from both the target and its overlay. Every shortest caller route and each changed file's own dependencies contribute required links, counted once per directed pair per comparison.

The suite checks exact ordered samples and total caller counts. It rejects unrelated paths, links absent from both graphs and extra callers or tests. Additional supporting links may follow a directed route beyond three hops. Each score below counts a path or link once per comparison. The consumer file determines the language of a link. Tests and callers can overlap.

| Language | Caller paths | Suggested tests | Required links |
| --- | ---: | ---: | ---: |
| Go | 120/120 | 36/36 | 150/150 |
| Python | 112/112 | 36/36 | 123/123 |
| TypeScript | 121/121 | 40/41 | 132/132 |
| JavaScript | 106/106 | 34/34 | 116/116 |
| Java | 116/116 | 37/37 | 125/125 |
| Rust | 134/134 | 37/37 | 177/177 |
| **Total** | **709/709** | **220/221** | **823/823** |

The switch to `main` produces 25 eligible tests. The report marks truncation and keeps the first 24. No comparison returned an unrelated caller or test.

## What fits in review context

A caller counts when its path appears in a JSON record or as a link endpoint. A test counts only with an explicit `candidate_test` record. The checker validates record contents, complete lines, byte limits and UTF-8. All required links and paths and every selected test must fit at 12 KiB for the 18 ordinary comparisons.

| Budget | Caller paths | Explicit tests | Required links |
| --- | ---: | ---: | ---: |
| 2 KiB | 208/709 | 67/221 | 218/823 |
| 4 KiB | 427/709 | 67/221 | 497/823 |
| 12 KiB | 709/709 | 220/221 | 823/823 |

The **wide fan-out** case has 1,028 TypeScript files. One changed dependency has 192 ordinary consumers and 64 tests. Three unrelated copies contribute 771 files with matching names. Tests sort after the ordinary consumers. The map counted all 256 callers, reported truncation and selected tests beyond the 80-path sample. A direct cache lookup returned the first 64 incoming links.

| Output | Caller paths | Explicit tests | Required links |
| --- | ---: | ---: | ---: |
| Report samples | 80/256 | 24/64 | 160/256 |
| 2 KiB | 22/256 | 4/64 | 18/256 |
| 4 KiB | 47/256 | 4/64 | 43/256 |
| 12 KiB | 147/256 | 4/64 | 143/256 |

Here the 12 KiB prompt names more callers than the path sample because it includes link endpoints. Only four suggested tests fit before links consume the remaining space. This separate stress case exposes the tradeoff between describing relationships and naming tests for review.

## Local timing

The lifecycle benchmark scales the ledger to 32 seeded groups and 3,671 files. It times local Git reads, map analysis, snapshot I/O and generation of a 12 KiB review context. Fixture setup, restoration of the prior target and correctness checks are outside the timer. Every mode analyzes the same six-file change, parses six overlay records and returns identical 7,522-byte context.

The figures are medians of five one-second samples on Linux amd64, Go 1.26.10, Git 2.43.0 and an AMD Ryzen 9 5900X with 24 logical CPUs. The ranges show the smallest and largest sample means. Allocated bytes are cumulative Go allocations per operation.

| Cache at start | Base parses | Reused | Median ms | Range ms | Allocated MiB |
| --- | ---: | ---: | ---: | ---: | ---: |
| Forced rebuild | 3,671 | 0 | 68.72 | 62.88–71.10 | 22.19 |
| Same target | 0 | 3,671 | 20.82 | 19.71–22.85 | 6.43 |
| Three missed pushes | 35 | 3,636 | 72.47 | 59.13–82.48 | 16.34 |

The unchanged target took about a third of the rebuild time. Updating the older target reused 99% of the files, yet its timing range overlapped the rebuild. Reconciliation still resolves links and writes a full snapshot. The benchmark does not isolate the cost of either step.

The separate prompt benchmark serializes the same change in a 151-file layout with 45 callers and 19 tests. Median times were 21.69 µs for 2 KiB, 24.80 µs for 4 KiB and 33.94 µs for 12 KiB. Actual output sizes were 2,031, 4,096 and 7,520 bytes.

Timing varies with machine load and filesystem caches. No test asserts elapsed time. The fixtures measure static retrieval for the selected source forms. They provide no estimate of live review latency, model judgment, runtime call coverage, or performance on other project conventions.
