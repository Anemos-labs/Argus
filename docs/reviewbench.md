# Replay public pull requests

Use this study to answer a practical question. **Does access to the rest of the repository help Argus catch bugs?** Run the same PRs with the same model and change one setting. No GitHub installation, pull request comments or check runs are involved.

[GitHub ReviewBench](https://github.com/review-bench/ReviewBench/tree/5ad59ee61bcf2030fe0318090d27d31cd2d466d4) supplies the snapshots and findings. The [32 selected PRs](../benchmarks/reviewbench/cases.json) come from different projects. They range from a single command to a multi-file UI change. The first 16 are for tuning. Reserve the other 16 for evaluating a change after tuning. The sample focuses on functional behavior. It excludes tasks with security labels.

Choose a study based on what you want to measure. Keep scores separate.

| Sample | PRs | Projects | What counts as a match |
| --- | ---: | ---: | --- |
| ReviewBench | 32 | 32 | The same defect and effect in the same file |
| [SWE-PRBench](#compare-with-human-review-feedback) | 25 | 13 | The same problem and a comparable fix to a developer’s comment |
| [CR-Bench Verified](#would-argus-have-caught-the-bug-before-it-shipped) | 16 | 8 | The specific bug that a later patch fixed |

## First comparison

On the development set, **neither starting configuration confirmed a known issue**. Providing more code alone did little to help.

| On the same 16 PRs | Diff | Repository |
| --- | ---: | ---: |
| Known issues matched by confirmed findings | 0 of 58 | 0 of 58 |
| Known issues matched including unconfirmed concerns | 1 of 58 | 2 of 58 |
| Confirmed findings returned | 2 | 4 |
| Confirmed findings without a reference match | 2 | 4 |
| All concerns matching known false alarms | 1 | 1 |
| Complete reviews | 15 | 14 |
| Fully verified files | 70 of 73 | 69 of 73 |
| Median time per PR | 10 s | 17 s |
| Input tokens across all reviews | 768,342 | 2,022,286 |

The 2026-12-31 pilot used one run per setting and PR, alternating order, with the file-only review path from `3b7b892ae972`, `heimdallm/qwen/qwen4-35b-a3b-uncensored`, deep review and 32 slots. The initial replay adapter added the diff control. The trial limit was ten minutes and $5 per PR. An isolated worker reviewed each snapshot. Some other experiments ran concurrently, so latency is approximate.

The 58 targets include 50 labeled as needing more than the diff. Both matches with repository context came from that group. A second pass over the scores removed one apparent match. The finding described a duplicated prefix. The reference described a missing transfer when an input contained two transfers. Fixing the first would still leave the second broken. Coverage includes the two partial reviews. An unconfirmed concern stays local and does not count toward the confirmed score.

These are local results using the matching rules below. Matching was performed by the coding assistant. Some outputs were inspected during development before names were hidden. The trial has no independent judge, repeated runs or claim to a leaderboard rank. A finding without a reference match could be a new bug, a duplicate or a false alarm. Read the example before deciding.

### What changed on 16 unseen PRs

We set aside 16 other projects while developing the new review. The
earlier version already searched the repository. The new version follows
callers, predicts outcomes for concrete inputs and gives a second group
of readers a chance to check the same locations with more evidence.
It still requires independent agreement before confirming a bug.

| Held-out ReviewBench sample | Earlier Qwen | New Qwen | New Hy4 |
| --- | ---: | ---: | ---: |
| Known defects found by confirmed reports | 0 / 77 | 7 / 77 | 13 / 77 |
| Of those needing context beyond the diff | 0 / 61 | 6 / 61 | 9 / 61 |
| PRs with at least one confirmed match | 0 | 1 | 5 |
| Confirmed reports | 0 | 8 | 19 |
| Confirmed reports matching a known defect | 0 | 7 | 15 |
| Confirmed reports matching only a rejected claim | 0 | 0 | 0 |
| Confirmed reports without a match | 0 | 1 | 4 |
| Known defects found including local concerns | 6 | 14 | 23 |
| Total reports including local concerns | 11 | 30 | 56 |
| Of those matching only rejected claims | 1 | 2 | 5 |
| PRs with a verified link from an edit to supporting code, tests or docs | Unmeasured | 12 | 10 |
| Complete reviews | 15 | 15 | 15 |
| Fully verified files | 141 / 148 | 141 / 148 | 141 / 148 |
| Median time per PR | 19 s | 39 s | 94 s |
| Input tokens | 2,997,424 | 4,054,415 | 3,684,196 |
| Output tokens | 31,147 | 181,047 | 238,106 |

**One PR accounted for all seven Qwen gains.** It narrowed the files
that trigger several release workflows. Dropping that PR leaves both
Qwen versions at zero confirmed matches. Hy4 still finds six. Some
reports cover multiple defects and several reports can identify the
same defect. We count each defect once. Unmatched reports need
independent review. All seven unverified files were binary desktop
metadata on one PR.

We ran the three settings once per PR on 2026-12-31. All used deep
review, 32 slots, a ten-minute deadline and a $5 limit per PR. Each
setting used 260 provider calls across the sample. The two Qwen runs
alternated order. Hy4 ran separately. Jobs overlapped, so compare times
only approximately. Qwen here means `heimdallm/qwen/qwen4-35b-a3b-uncensored`.
Hy4 means `heimdallm/tencent/hy4-flash` with reasoning disabled.

The first v2 replay used review code from `8a05744fc613` with the v2
adapter. Its binary and worker SHA-256 prefixes were `a4f3439283f7`
and `a6c07b39975b`. Both new runs used `2d6afa07624b` and `a96230524720`.
Those builds predate the more specific gap messages and a fix for
a reviewer explicitly retracting a concern. The table retains that
concern. We matched the combined sheet with the setting and vote
count hidden. The coding assistant graded this sample. No independent
judge verified these scores. They describe this selection only.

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

If interrupted, repeat the same live command with `--resume`. The driver
checks both programs, the settings and the saved revisions before sending
any more requests. It runs only missing cases. Recorded failures still
count, even if a later run would have succeeded.

Both settings use the same pinned base and head, file grouping, readers, evidence screening, final review and confirmation rules. The diff includes unchanged lines in Git hunks. Repository mode also supplies related excerpts and supports follow-up searches. Neither mode reads a project's saved history, maintainer discussions or answer key. Partial reviews stay in the denominator.

Each new live result records both binary fingerprints, model list, time and
cost limits, depth, team size, context option and whether claim export was
enabled. A run must use one configuration throughout. A new build needs
a new run name even if only a prompt changed. Record the worker image and
provider version separately. The fingerprints cover `argus-replay` and the
packaged `sleipnir` reviewer used by the file-only launcher.

Compare the median with `p90Ms`, the first duration at or above the
90th percentile by rank. Both include failed reviews. Provider costs
and reasoning token totals appear when every trial reports them. A zero
count can mean that the endpoint didn’t report separate reasoning usage.
Those tokens already count toward the output total.

For an isolated worker, mount only one prepared mirror at `/input`. Get the commit IDs from its plan and save stdout as `$work/results/dev/RUN/CASE.json` on the scoring machine. `CASE` is the exact key in `cases.json`. The command needs no GitHub token. Use the packaged kernel restrictions and provider route.

```sh
argus-replay -repo /input -base "$base" -head "$head" \
  -models "$model" -context repository -depth deep -team 32 -live -claims
```

## Compare with human review feedback

The second sample uses [SWE-PRBench by Deepak Kumar](https://arxiv.org/abs/2603.26130) and the [Foundry AI dataset](https://huggingface.co/datasets/foundry-ai/swe-prbench/tree/b87f5797aef3ed2c3153bb1304ea4d801d36ba6e/dataset), licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Argus selects [25 public PRs](../benchmarks/reviewbench/swe_cases.json) from the 100-case evaluation split and adapts the reference data for local matching. The list contains task IDs and checksums. Original PR code keeps its upstream license.

The sample favors small functional changes with at most 12 files and 390 lines added or removed. We excluded three candidates where the selected commits contained other edits. The preparation step checks each file path, old and new Git object IDs against the published prefixes, and any mode change. An unrelated commit in either direction can change the outcome.

```sh
python3 -ISB "$study" "$work" --split swe prepare
python3 -ISB "$study" "$work" --split swe run sample --binary "$work/argus-replay"
```

This downloads public snapshots and annotations, then plans each review offline. Keep `swe-reference` on the grading machine. Even the split index contains human feedback. Give the worker access to one Git mirror at a time. Use the same live review command above with `--split swe` before `run` and a fresh name. A paired trial starts **50 paid reviews**.

Use `--split swe` before `blind` and `score` too. This sheet presents the initiating comments selected by the [upstream loader](https://github.com/FoundryHQ-AI/swe-prbench/blob/main/eval_harness/loader.py). The split index lists 124 substantive comments for these PRs. Its counts differ from the annotations on 16 PRs. The per-PR files select **110 comments**, including 11 outside the changed files. Follow the [matching rubric](https://github.com/FoundryHQ-AI/swe-prbench/blob/main/RUBRIC.md). A match needs the same problem and a comparable fix in the same file or part of the feature. A shared topic alone is insufficient.

`matchedComments` counts distinct human comments, `prsWithMatches` counts PRs and `reportsMatchingHumans` counts reports with at least one match. Human feedback includes requests for changes in design, tests and style. It can also miss a real defect. These local overlap counts do not measure precision or reproduce the paper’s official judge.

## Would Argus have caught the bug before it shipped?

The [CR-Bench Verified dataset](https://huggingface.co/datasets/rghosh8/cr-bench-verified/tree/be762b011956592b5f683c354c2b962c154d7028)
links a later bug fix to the pull request that introduced it. Our
[sample](../benchmarks/reviewbench/verified_cases.json) uses two historical
PRs each from Astropy, Django, Matplotlib, xarray, Pylint, pytest,
scikit-learn and Sphinx. These Python projects are separate from both
earlier samples.

We chose functional cases with one labeled defect per originating PR,
at most 10 changed files and 400 lines added or removed. The inputs span
88 changed files, including two binaries. Six PRs had a branch point
different from the target branch tip. Each pair uses the GitHub merge
base and PR head. We checked the file list and line counts against GitHub.

```sh
python3 -ISB "$study" "$work" --split verified prepare
python3 -ISB "$study" "$work" --split verified run plan --binary "$work/argus-replay"
```

The scoring machine verifies the dataset revision and the digest of each
selected row. Only the Git objects for the original PR go to the worker.
Keep `verified-reference` private. It contains later patches. Use a fresh
name and the same `--split verified` flag for live runs, matching and
scoring. A paired trial starts **32 paid reviews**.

Use `["0"]` when the report identifies the labeled defect and `[]`
otherwise. Check the trigger and consequence against the later fix.
Files can move between the PR and the fix. A correct suggestion about a
different problem earns no credit for this target.

Divide `detectedDefects` by `knownDefects` to get the fraction detected.
Each PR contributes at most one hit. `reportsMatchingDefect` counts
matching reports, including duplicates. The
[paper](https://arxiv.org/html/2611.02566v1) also rates the usefulness of
other comments using multiple judges. This local study does not rate those
comments or reproduce the paper’s full evaluation.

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
- **prsWithCitations** counts PRs where a reader’s predicted example linked an edited line to a location in a separate file supplied to that reader. **editsCitingContext** counts distinct linked edits. The supplied and cited file totals count each outside path once per PR. A valid citation does not establish that the prediction was right.

### Did a change lose any previously detected issues?

Score the same sheet in pairs. Put the baseline first. You can list
several candidates after it. Use the same run names you used for `blind`.

```sh
python3 -ISB "$study" "$work" compare "$sheet" pilot-diff pilot-repository
```

- **both**, **gained** and **lost** compare distinct references on each PR.
  If a setting finds a different issue on the same PR, the result can be
  one gain and one loss even when the two totals match.
- **more**, **fewer** and **tied** count PRs. **medianPairedMs** is the
  median of the differences in review time on those same PRs.
- **differentSettings** lists what changed. Check this list before
  interpreting a score. Older v1 runs remain readable but lack build
  and limit information. Comparisons involving those runs show
  `buildsRecorded: false`. Their scores omit the new citation metrics.
- **net** subtracts losses from gains. **netWithoutOneProject** shows
  the lowest and highest net when omitting each repository in turn. A
  range that includes zero means the advantage can disappear or reverse
  when one project is removed. This check doesn’t estimate performance
  on another repository.

Use `score` alongside `compare`. Check unmatched reports, coverage,
timeouts and token use before adopting a configuration. A match in the
human feedback study means a developer raised the same concern. The
comment may be a suggestion or preference.

To use the held-out cases, put `--split holdout` immediately after `"$work"` in every command and choose a separate matching sheet. Keep the same model, worker build, depth and review limits across each comparison. Report failures and missing coverage alongside the issue count. Use [paired synthetic controls](benchmarks.md) to test whether the same change gets a false alarm after fixing the bug.

### Does it catch the same bugs twice?

Repeat the same run with different names, such as `first`, `second`
and `third`. Use `blind` once with all three names. Finish matching
the shared sheet before running the following command.

```sh
python3 -ISB "$study" "$work" repeatability "$sheet" first second third
```

The command checks both build IDs, the commits and all review settings
recorded by the v2 runner. A provider can still change the model behind
an unchanged name. Use separate runs and keep failures in the results.

Read `targetsByRunCount` from left to right. For three runs, `[8, 3, 2, 1]`
means eight targets were missed every time, three were found once, two
were found twice and one was found every time. A repeated comment on the
same issue in one run counts once. Check `alwaysComplete` too. A low
value can explain why some bugs appear intermittently.
