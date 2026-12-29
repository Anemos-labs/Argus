# Measuring map reuse and memory freshness

The [benchproof tests](../tests/benchproof/) generate a temporary Git repository and call the production code map and memory APIs together. They use synthetic Go, TypeScript and Python files. The suite needs Go and Git. It runs locally without GitHub, a model, Docker or external services.

## What has to stay correct

The first PR changes one shared value in each language. The expected impact set contains six callers, including a two-way TypeScript import and two-hop Go and Python dependencies. A second pass must return the same paths, links and review context with zero baseline parses.

Three commits then land without intervening reviews. A Go caller changes, a Python adapter disappears and the TypeScript convention changes. A second PR restores the old TypeScript value. The working tree is left on that PR to catch accidental reads of untrusted evidence.

| Check | Required outcome |
| --- | --- |
| Refresh after missed commits | All five current callers appear. Removed and disconnected callers disappear. The report matches a clean rebuild after excluding the parse and reuse counters. |
| Validate five notes against the trusted branch | Three project notes are excluded because an evidence file changed, disappeared or changed within a multi-file set. One unchanged project note and one explicit organization policy remain. The PR cannot restore trust. |
| Review a sibling PR and an older open PR | Three isolated definitions with the same names produce zero affected callers. The older PR includes only its own changes from the fork point and uses current dependency links. |
| Rebuild concurrently for sibling PRs | Each review sees only its own overlay. Both see the same current evidence. |
| Change repository identity while keeping the Git objects identical | A same-owner rename retains history. A new repository at the old name receives only shared policy. A new installation starts with no context. |

Run the checks with the race detector.

```sh
go test -race -shuffle=on -count=5 ./tests/benchproof
go vet ./tests/benchproof
```

## Local measurements

On 2026-12-29, all 180 timed operations passed on Linux amd64 with Go 1.26.10, Git 2.43.0 and `-cpu=2`. The larger fixture adds 200 isolated files per language. Its current baseline has 611 tracked inputs, including `go.mod`. All three modes prepared context for the same three-file proposal and reported the same five affected callers. Each operation started with four project notes verified against the original commit and one operator-confirmed organization policy. Each excluded the same three stale notes.

| Starting index | Baseline parsed | Baseline reused | PR parsed | Median batch mean | Range of batch means |
| --- | ---: | ---: | ---: | ---: | ---: |
| Forced rebuild | 611 | 0 | 3 | 93.3 ms | 73.1–482.4 ms |
| Current baseline | 0 | 611 | 3 | 41.3 ms | 28.6–47.1 ms |
| Three commits behind | 5 | 606 | 3 | 64.5 ms | 44.8–298.5 ms |

Times are the median of six batch means, ten operations per batch. Each possible ordering of the three modes ran once. The timer covers local Git reads, map analysis and persistence, graph context formatting, and memory revalidation. Fixture creation, restoring historical evidence, priming the cache and checking the answers happen outside the timer. Forced rebuild bypasses the application cache. The operating system's file cache was left intact.

The delayed refresh reused 606 of 611 baseline records (99.2%). Reuse still requires dependency resolution, comparison and evidence checks. The wide timing ranges make the parse counts a better regression check than a fixed latency threshold. No network, clone, model or publication time is included. These results describe one synthetic graph and cannot establish PR review accuracy or a competitive ranking. Unchanged evidence files can still support a claim whose meaning has drifted elsewhere.

Reproduce the measurement order with the following shell loop.

```sh
set -e
for order in "Rebuild Warm Skipped" "Warm Skipped Rebuild" "Skipped Rebuild Warm" \
             "Rebuild Skipped Warm" "Skipped Warm Rebuild" "Warm Rebuild Skipped"
do
  for mode in $order
  do
    go test -run '^$' -bench "^BenchmarkReviewContext$/^${mode}$" \
      -benchtime=10x -count=1 -cpu=2 ./tests/benchproof
  done
done
```
