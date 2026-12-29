# How much of the map reaches the reviewer?

`Report.BalancedPrompt(maxBytes)` is an experimental serializer for a [repository map](codemap.md). It consumes the same bounded report as `Report.Context`. The existing serializer, stored maps and report JSON are unchanged. This comparison measures the evidence available to a reader. It does not measure whether a model interprets that evidence correctly.

## Reading the alternative

The opening line marks paths as untrusted data and asks the reader to verify the old or new source. At 1 KiB and above, a second line includes map counts. Its limit flag describes the underlying map. The prompt always represents a sample and can omit records independently of that flag.

Each subsequent line is one JSON array. A path has a local ID, role and name. A link has two previously declared IDs and a kind. For example, the test below imports the changed file.

```jsonl
[1,"changed","src/price.ts"]
[2,"caller_test","src/price.spec.ts"]
[2,1,"imports"]
```

IDs start at one and have meaning only within a single prompt. Roles are `changed`, `caller`, `changed_test`, `caller_test`, `test` and `file`. The last two allow test suggestions and link endpoints outside the sampled caller list. A file can be related to the change in either revision. A suggested test is a source path, with no claim that it was run.

Each round offers a changed path and a test suggestion, then alternates between one and two source links. Paths are declared once, with all their roles. The serializer then tries remaining sampled callers and configuration links. A link and any missing path declarations must fit together. If they exceed the remaining space, the next shorter candidate can still fit. A budget smaller than the opening line returns an empty string.

## Evidence at fixed byte limits

Each pair below shows **current → balanced** on the same reports from [the replay suite](map-proof.md). The ordinary case is a six-file PR in a 151-file project after three missed pushes. The monorepo totals cover 18 comparisons in 811 files. The fan-out case changes one dependency in a 1,028-file project with 256 consumers in one of four matching namespaces.

The checker counts a path if it appears directly or as a link endpoint. A test needs an explicit test role. Required links include shortest routes to a changed file and direct dependencies of changed files. Totals count a path or directed pair once per comparison. The three cases are reported separately because some of their source patterns overlap.

| Case | Bytes | Changed paths | Caller paths | Suggested tests | Required links |
| --- | ---: | ---: | ---: | ---: | ---: |
| Ordinary | 512 | 4 → 3 | 4 → 4 | 0 → 2 | 0 → 3 |
| | 1,024 | 5 → 6 | 7 → 9 | 4 → 5 | 3 → 7 |
| | 2,048 | 5 → 6 | 14 → 27 | 4 → 14 | 14 → 20 |
| | 4,096 | 6 → 6 | 34 → 45 | 4 → 19 | 36 → 47 |
| | 12,288 | 6 → 6 | 45 → 45 | 19 → 19 | 47 → 47 |
| Monorepo | 512 | 59 → 44 | 78 → 81 | 16 → 43 | 0 → 69 |
| | 1,024 | 71 → 76 | 123 → 153 | 67 → 79 | 68 → 135 |
| | 2,048 | 69 → 103 | 208 → 347 | 67 → 178 | 218 → 274 |
| | 4,096 | 102 → 115 | 427 → 650 | 67 → 220 | 497 → 693 |
| | 12,288 | 115 → 115 | 709 → 709 | 220 → 220 | 823 → 823 |
| Fan-out | 512 | 1 → 1 | 7 → 7 | 3 → 3 | 0 → 4 |
| | 1,024 | 1 → 1 | 10 → 16 | 4 → 7 | 5 → 9 |
| | 2,048 | 1 → 1 | 22 → 37 | 4 → 16 | 18 → 21 |
| | 4,096 | 1 → 1 | 47 → 76 | 4 → 24 | 43 → 51 |
| | 12,288 | 1 → 1 | 147 → 184 | 4 → 24 | 143 → 160 |

At 512 bytes, the alternative sacrifices some changed path names for tests and links. At 2 KiB, the monorepo gains include 272 source links compared with 212 when excluding manifests. At 12 KiB, all sampled tests and links fit in the alternative on every fixture. The 18 prompts total 57,551 bytes, down from 127,729.

Report limits still apply. The monorepo has 221 eligible tests, one beyond a report's 24-test limit. The fan-out case has 64 eligible tests and 256 required links. Its 160 sampled links and 24 additional tests name 184 distinct consumers. The remaining consumers cannot be recovered by repacking the report. Higher coverage in aggregate does not guarantee more useful evidence on every PR. Numeric IDs also require the reviewer to follow references.

## Serialization cost

The benchmark repeatedly serializes an existing report. The figures are medians of five one-second samples with Go 1.26.10 on Linux amd64 and an AMD Ryzen 9 5900X. They exclude Git, map construction, model inference and posting. Byte counts do not predict the token cost of a particular model.

| Case | Budget | Output bytes | µs per call | Allocated bytes per call |
| --- | ---: | ---: | ---: | ---: |
| Ordinary | 2 KiB | 2,031 → 2,041 | 18.97 → 13.12 | 16,965 → 15,079 |
| Ordinary | 12 KiB | 7,520 → 3,414 | 37.58 → 20.34 | 51,335 → 28,652 |
| Fan-out | 2 KiB | 2,044 → 2,047 | 21.41 → 15.38 | 17,173 → 15,040 |
| Fan-out | 12 KiB | 12,262 → 10,163 | 67.85 → 57.41 | 83,557 → 47,068 |

## Reproduce

```sh
go test -run '^TestMapBudget$' -count=1 -v ./tests/mapproof
go test -run '^TestBalancedPrompt' -count=1 ./internal/codemap
go test -run '^$' -bench '^BenchmarkMapBudget$' -benchmem -count=5 -benchtime=1s ./tests/mapproof
```
