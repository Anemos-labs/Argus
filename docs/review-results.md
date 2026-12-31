# What Argus caught and missed

**Giving reviewers the repository helped on some PRs and hurt on
others.** On the same 16 PRs, Qwen confirmed two more known issues
with repository context and Hy4 confirmed two fewer. The strongest
result on a separate sample was 13 of 77. On another, every setting
missed all 40 with its confirmed findings. The labels, projects and
settings differ. Keep the results separate.

[Reproduce the studies](reviewbench.md) and compare the two versions of
each PR before deciding whether a setting is better. A reviewer can match
a known issue without confirming it. Those concerns stay local. The
tables count each reference at most once per review even when several
comments describe it. An unmatched report needs independent assessment.

For a separate check of how well Argus [finds functions and recognizes
calls](review-navigation.md), we used a parser on the public snapshots.
Those counts give no credit toward bug detection. We also checked
[how often the final reviewer named the right file](review-navigation.md#why-was-a-file-still-unverified)
and [what happened when we mixed models](#does-combining-models-help).

## Does seeing other files help?

On 2026-12-31 we tested [16 more PRs](reviewbench.md#does-reading-other-files-help)
from 16 different projects. ReviewBench labels 22 issues as visible
from the diff, 45 as needing related files and 8 as needing wider
project knowledge. We chose PRs with at least one issue in the last
two groups. This set puts more weight on context than a random sample.

| Same 16 PRs | Qwen diff | Qwen repository | Hy4 diff | Hy4 repository |
| --- | ---: | ---: | ---: | ---: |
| Matched by confirmed reports, out of 75 | 0 | 2 | 4 | 2 |
| Of the 22 visible from the diff | 0 | 1 | 1 | 0 |
| Of the 45 needing related files | 0 | 1 | 2 | 1 |
| Of the 8 needing wider knowledge | 0 | 0 | 1 | 1 |
| PRs with a confirmed match | 0 | 2 | 3 | 2 |
| Confirmed reports | 2 | 5 | 18 | 17 |
| Matches including local concerns | 3 | 3 | 8 | 8 |
| Reports including local concerns | 22 | 22 | 72 | 64 |
| Fully verified files, out of 118 | 115 | 115 | 115 | 114 |
| Median time per PR | 27 s | 48 s | 131 s | 243 s |
| Input tokens | 1,709,733 | 7,050,766 | 1,512,701 | 6,562,314 |

In repository mode Qwen confirmed one issue that a reviewer could
have seen from the diff and one that needed other files. It used
over four times the input. The two gains came from different projects.
If we include local concerns, it gained one match and lost one.

Hy4 took nearly twice as long in repository mode and confirmed two
fewer issues. It gained one and lost three. Its number of matches
including local concerns held steady, but only two issues matched
in both runs. One confirmed report in diff mode and two in repository
mode matched concerns the dataset labeled false alarms. Access to more
code helped in some cases and didn’t guarantee a better review.

Each arm had two files withheld and one reviewed in part by privacy
filters. In repository mode with Hy4, a final check also failed on
one file after readers had returned answers. Every PR counts.

The two modes alternated order for each model. We used the same
[review code](https://github.com/Anemos-labs/Argus/pull/101), worker,
model settings, budget and deadline in each pair. The review binary
and worker hashes start with `d36ad7a7880e` and `a96230524720`.
We used deep review with 32 slots, a ten-minute deadline and a $5
ceiling per PR. Models and sources of variation are described below.
An assistant graded the reports without seeing the mode, vote count or
model. We had no independent grader. Jobs overlapped. Times include
provider delays. A single run per setting can’t prove an improvement.

### What the same build did on other samples

| Sample | Model | Confirmed matches | Including local concerns | Confirmed reports | Median |
| --- | --- | ---: | ---: | ---: | ---: |
| ReviewBench development | Qwen | 5 / 58 | 10 / 58 | 6 | 41 s |
| ReviewBench development | Hy4 | 6 / 58 | 15 / 58 | 8 | 129 s |
| ReviewBench held out | Qwen | 2 / 77 | 13 / 77 | 3 | 44 s |
| ReviewBench held out | Hy4 | 13 / 77 | 21 / 77 | 22 | 146 s |
| SWE-PRBench human comments | Qwen | 0 / 110 | 1 / 110 | 7 | 39 s |
| CR-BugBench fixed defects | Qwen | 1 / 16 | 2 / 16 | 7 | 47 s |
| Validation Bench | Qwen | 0 / 40 | 0 / 40 | 1 | 45 s |
| Validation Bench | Hy4 | 0 / 40 | 3 / 40 | 2 | 151 s |

On the held-out PRs, Hy4 confirmed at least one issue in five projects.
Eleven of its 13 matches were issues needing related files. Qwen’s two
matches came from one PR. Hy4 also produced 73 reports including
unconfirmed concerns, compared with Qwen’s 26. On seven patched
CR-BugBench comparisons Qwen confirmed the known defect on one
original and none of the repaired versions. In Validation Bench,
two of Hy4’s three local matches concerned bugs fixed later. None made
it through confirmation. We kept the confirmation requirement.

We also tried adding extra caller and definition excerpts based on
early reports. In three separate development runs, Qwen matched 2 of
58 issues with those excerpts at the final step, 3 with them before
the second round, and 3 when we also followed examples suggested by
the first round. The second run left one file unverified. The builds
were `2783e36d2331`, `34668455db68` and `754aec25a550`. These were
experiments. We did not ship them.

## Does combining models help?

Hy4 alone confirmed the most known defects on these 16 development PRs.
Combining the models brought more real issues to local review, along
with more warnings to sort through. [GitHub’s experiments with mixed
reviewers](https://github.blog/ai-and-ml/github-copilot/more-agents-fewer-blind-spots-inside-github-copilot-code-review/)
motivated testing both orders.

| Models in order | Confirmed matches / 58 | Confirmed reports | Matches including concerns | Reports including concerns | Median |
| --- | ---: | ---: | ---: | ---: | ---: |
| Qwen | 3 | 4 | 6 | 15 | 38 s |
| Hy4 | 8 | 12 | 13 | 31 | 165 s |
| Qwen, Hy4 | 5 | 6 | 16 | 39 | 127 s |
| Hy4, Qwen | 7 | 12 | 11 | 35 | 153 s |

The mixed runs split the available readers between the two models.
Each model also did a final check. The order can change which model
selects evidence. All four settings verified 73 of 73 files. Only the
last run confirmed a report matching a known false alarm. A single
report can match more than one issue.

These were interleaved trials with review binary `93a088df7b55`, worker
`a96230524720`, repository context, deep review, 32 slots, ten minutes
and a $5 cap per PR. We used the same Qwen and Hy4 models and grading
method as above. This small sample includes examples used during
development. Repeating one model can also change which bugs it finds.
We kept the project’s model selection.

## Earlier comparisons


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

The coding assistant applied the [matching rules](reviewbench.md#match-issues-then-score).
Some outputs were inspected during development before names were hidden.
This pilot had one run per configuration and no independent judge.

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

The same three builds also reviewed the 16 development PRs. The earlier
Qwen version confirmed none of 58 known defects. The newer Qwen and
Hy4 versions confirmed six and eight respectively. Each setting used 180
calls. Median times were 16, 33 and 83 seconds. We used those projects
while developing the reviewer, so the held-out results above are a
better test of how well it generalizes.

## Can the same review catch the bug twice?

We ran the same 16 development PRs twice with Qwen and unchanged settings.
Both builds reserved space for follow-up questions. One also gave early
reviewers a short list of additional places to look. We reversed the order
of the two builds for the repeat.

| Confirmed matches out of 58 known defects | First run | Second run | In both runs |
| --- | ---: | ---: | ---: |
| Reserve space | 3 | 4 | 2 |
| Also suggest locations | 10 | 4 | 3 |

**The seven-defect lead disappeared on the repeat.** Both runs of each
build finished every PR. The location hints helped reviewers request
specific code, but these results don’t establish a consistent gain in
confirmed defects. Including local concerns, six defects matched both
runs with reserved space and seven with location hints.

These were development builds `d4dee7833137` and `d2799dc4d85f` with
worker `a96230524720` and the same depth, model and limits as the
held-out Qwen run. The PRs were also used for tuning. The builds
predate the larger deep review allowance.

## Comparing with human feedback

[SWE-PRBench](reviewbench.md#compare-with-human-review-feedback)
asks whether the reviewer raises the same problem with a comparable
fix. **No report in these three earlier runs matched a human comment.** The
110 comments include suggestions about design, tests, wording and style.
Argus looks for functional regressions. A difference in scope explains
some misses. We also saw mistakes in the review itself.

| 25 public PRs | Earlier Qwen | New Qwen | New Hy4 |
| --- | ---: | ---: | ---: |
| Matching human comments | 0 / 110 | 0 / 110 | 0 / 110 |
| Confirmed reports | 1 | 8 | 10 |
| Reports including local concerns | 7 | 24 | 48 |
| PRs with a checked reference to an outside file | Unmeasured | 19 | 19 |
| Complete reviews | 25 | 25 | 25 |
| Fully verified files | 105 / 105 | 105 / 105 | 105 / 105 |
| Median time per PR | 15 s | 37 s | 90 s |

For example, on [Vega #4219](https://github.com/vega/vega/pull/4219),
several local concerns said an empty domain reached a calculation before
the guard ran. The [two helpers](https://github.com/vega/vega/blob/50dc5f56f18a435529a8154d41e2db2408650c21/packages/vega-util/src/transform.ts#L34-L66)
check for emptiness before calling the transform. We gave these concerns
no credit. We haven’t independently classified every unmatched report.

The builds and settings match the held-out comparison above. We graded
all three together with the run labels and confirmation counts hidden.
These are local overlap counts. They don’t reproduce the benchmark’s
official evaluation or measure how often a developer would act on a report.

## Bugs fixed after the original PR

[CR-Bench Verified](reviewbench.md#would-argus-have-caught-the-bug-before-it-shipped)
connects one specific bug per PR to a later fix. These runs used the same
three builds and settings as the held-out ReviewBench study above.

| 16 Python PRs | Earlier Qwen | New Qwen | New Hy4 |
| --- | ---: | ---: | ---: |
| Known defects found by confirmed reports | 0 / 16 | 2 / 16 | 1 / 16 |
| Confirmed reports that matched a defect | 0 / 1 | 2 / 7 | 1 / 8 |
| Known defects found including local concerns | 0 | 3 | 2 |
| Reports including local concerns | 11 | 23 | 33 |
| Complete reviews | 15 | 15 | 14 |
| Fully verified files | 86 / 88 | 86 / 88 | 85 / 88 |
| Median time per PR | 20 s | 41 s | 109 s |

In the CPU detection example, rounding a fractional allocation down to
zero produced an invalid worker count. We credited that defect across
the quota and shares paths. The same clamp fixes both. A claim about
handling a malformed configuration file received no credit.

### Reports before and after a patch

We also [applied seven complete fixes](reviewbench.md#does-a-finding-disappear-after-a-repair)
to copies of the original PRs. These replays used a later development
build (`29c29e651b81`, worker `a96230524720`) with the same model names,
review depth, team setting and limits. All 14 snapshots completed per
model.

| Target reported on | Qwen confirmed | Hy4 confirmed | Qwen including local | Hy4 including local |
| --- | ---: | ---: | ---: | ---: |
| Original only | 1 | 2 | 3 | 2 |
| Both | 0 | 0 | 0 | 0 |
| Patched only | 0 | 0 | 0 | 0 |
| Neither | 6 | 5 | 4 | 5 |

Neither setup repeated the target after the fix. Both missed most
original defects. The patched snapshots still produced four other
confirmed reports with Qwen and seven with Hy4. We haven’t independently
judged whether those other reports were valid.

## Mixed-language projects

[Validation Bench](reviewbench.md#can-the-review-catch-defects-across-a-larger-project)
is a harder sample for Argus. The early build failed on a large source
tree before recording file coverage. The later build read that tree. The
three runs returned only six confirmed reports in total, all about other
issues.

| 18 PRs | Earlier Qwen | Larger tree support with Qwen | Larger tree support with Hy4 |
| --- | ---: | ---: | ---: |
| Known defects found by confirmed reports | 0 / 40 | 0 / 40 | 0 / 40 |
| Of those identified by a later fix | 0 / 18 | 0 / 18 | 0 / 18 |
| Known defects found including local concerns | 0 | 0 | 1 |
| Confirmed reports | 1 | 2 | 3 |
| Reports including local concerns | 3 | 8 | 17 |
| Complete reviews | 17 | 18 | 18 |
| Fully verified files across the sample | 58 / 62 | 62 / 62 | 62 / 62 |
| Median time per PR | 37 s | 46 s | 102 s |

The earlier build IDs match the first column of the held-out study.
The larger tree trials used `ee5e5980b46a` and worker `a96230524720`.
We counted the failed PR’s four files using the pinned file list.
The scoring tool counts only files in recorded coverage, so its earlier
run reports 58 of 58 alongside one failed PR.

These comparisons were run on 2026-12-31. An assistant matched the
reports with model names, run labels and vote counts hidden. This small,
selected sample and a single grader cannot establish a ranking against
other review tools.
