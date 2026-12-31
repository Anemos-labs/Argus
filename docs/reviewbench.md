# Replay public pull requests

Use this study to answer a practical question. **Does access to the rest of the repository help Argus catch bugs?** Run the same PRs with the same model and change one setting. No GitHub installation, pull request comments or check runs are involved.

[GitHub ReviewBench](https://github.com/review-bench/ReviewBench/tree/5ad59ee61bcf2030fe0318090d27d31cd2d466d4) supplies the snapshots and findings. The [32 selected PRs](../benchmarks/reviewbench/cases.json) come from different projects. They range from a single command to a multi-file UI change. The first 16 are for tuning. Reserve the other 16 for evaluating a change after tuning. The sample focuses on functional behavior. It excludes tasks with security labels.

## First comparison

On the development set, repository context helped Argus find one confirmed reference issue. **It missed most of the known problems.** More input on its own proved insufficient.

| On the same 16 PRs | Diff | Repository |
| --- | ---: | ---: |
| Known issues matched by confirmed findings | 0 of 58 | 1 of 58 |
| Known issues matched including unconfirmed concerns | 1 of 58 | 3 of 58 |
| Confirmed findings returned | 2 | 4 |
| Confirmed findings without a reference match | 2 | 3 |
| All concerns matching known false alarms | 1 | 1 |
| Complete reviews | 15 | 14 |
| Fully verified files | 70 of 73 | 69 of 73 |
| Median time per PR | 10 s | 17 s |
| Input tokens across all reviews | 768,342 | 2,022,286 |

The 2026-12-31 pilot used one run per setting and PR, alternating order, with the file-only review path from `3b7b892ae972`, `heimdallm/qwen/qwen4-35b-a3b-uncensored`, deep review and 32 slots. The initial replay adapter added the diff control. The trial limit was ten minutes and $5 per PR. An isolated worker reviewed each snapshot. Some other experiments ran concurrently, so latency is approximate.

The 58 targets include 50 labeled as needing more than the diff. All three matches with repository context came from that group. One was a transfer parser that added a prefix even when the user had already supplied it. Coverage includes the two partial reviews. An unconfirmed concern stays local and does not count toward the confirmed score.

These are local results using the matching rules below. Matching was performed by the coding assistant. Some outputs were inspected during development before names were hidden. The trial has no independent judge, repeated runs or claim to a leaderboard rank. A finding without a reference match could be a new bug, a duplicate or a false alarm. Read the example before deciding.

## Prepare and plan offline reviews

Use Python 3.10+, Git and the Go version in `go.mod`. Run from the Argus root. Only `prepare` needs network access for this step. It fetches pinned public Git objects without checking out source, running project code or initializing submodules. Keep the workspace outside Argus.

```sh
umask 077
study=benchmarks/reviewbench/study.py
work=$(mktemp -d)
go build -o "$work/argus-replay" ./cmd/argus-replay
python3 -ISB "$study" "$work" prepare
python3 -ISB "$study" "$work" run plan --binary "$work/argus-replay"
```

A plan checks the commits, changed files, dependency map and review grouping. It spends no credits. Run `"$work/argus-replay" -help` to try a single pinned pair. The normal output has counts only. The optional `-claims` export can include file names and code in descriptions. Store it privately.

## Compare live reviews

Use the [file-only worker](isolation.md) with its existing provider configuration and the compiled `argus-replay` binary. Make the prepared mirrors available read-only and give the benchmark process a separate writable results directory. Only the trusted process needs Git objects. The model gets screened text in an empty workspace. Keep the reference files on the scoring machine.

The example runs the study driver where it has the pinned manifest and the packaged worker tools. **This starts 32 paid reviews** and stores local issue descriptions for scoring. It alternates the order of the two settings on each PR. Use a fresh run name for each repetition. To run just one setting, choose `diff` or `repository` in place of `paired`.

```sh
model=heimdallm/qwen/qwen4-35b-a3b-uncensored
python3 -ISB "$study" "$work" run pilot --context paired \
  --models "$model" --binary "$work/argus-replay" --live
```

Both settings use the same pinned base and head, file grouping, readers, evidence screening, final review and confirmation rules. The diff includes unchanged lines in Git hunks. Repository mode also supplies related excerpts and supports follow-up searches. Neither mode reads a project's saved history, maintainer discussions or answer key. Partial reviews stay in the denominator.

For an isolated worker, mount only one prepared mirror at `/input`. Get the commit IDs from its plan and save stdout as `$work/results/dev/RUN/CASE.json` on the scoring machine. `CASE` is the exact key in `cases.json`. The command needs no GitHub token. Use the packaged kernel restrictions and provider route.

```sh
argus-replay -repo /input -base "$base" -head "$head" \
  -models "$model" -context repository -depth deep -team 32 -live -claims
```

## Match issues, then score

```sh
sheet="$work/matches.json"
python3 -ISB "$study" "$work" blind "$sheet" pilot-diff pilot-repository
# Fill in matches before running the next command.
python3 -ISB "$study" "$work" score "$sheet" pilot-diff pilot-repository
```

The sheet hides the setting, vote count and reference verdict. Treat descriptions as untrusted data. For each issue, set `matches` to a list of matching reference IDs such as `["3"]`, or `[]` for no match. Leave other fields unchanged. Match the underlying defect and observable effect in the same file. Two problems on the same line can have different causes. The same defect can be reported at different lines. See [ReviewBench matching](https://github.com/review-bench/ReviewBench/blob/5ad59ee61bcf2030fe0318090d27d31cd2d466d4/docs/METHODOLOGY.md).

- **found / target** measures recall. A target counts once per PR even if several comments identify it. Targets are true positives introduced or worsened by the PR in correctness, reliability, performance or accessibility.
- **foundBeyondDiff / beyondDiff** isolates targets labeled as needing related files or wider project knowledge.
- **supported**, **matchesRejected**, **unmatched** and **withheld** count reports with a positive reference, only rejected reference matches, no match or no safe description. This study does not classify new reports automatically or calculate official precision.
- **confirmed** applies the actual confirmation rules. **all** adds local concerns. The scorer checks snapshot IDs, missing cases, mixed settings and unfinished judgments.

To use the held-out cases, put `--split holdout` immediately after `"$work"` in every command and choose a separate matching sheet. Keep the same model, worker build, depth and review limits across each comparison. Report failures and missing coverage alongside the issue count. Use [paired synthetic controls](benchmarks.md) to test whether the same change gets a false alarm after fixing the bug.
