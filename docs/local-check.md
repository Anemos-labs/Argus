# Check a change before opening a PR

Run `argus check --tests=first` to see up to eight tests for your edits.
Use `argus check` for the full report. Both work offline. You need Git and
a local checkout. Argus doesn't run tests or send code to a model.

## Install once

From a trusted Argus checkout, use the Go version in [go.mod](../go.mod).
Run `go install ./cmd/argus`. Add the [Go install directory](https://go.dev/doc/tutorial/compile-install)
to your PATH if necessary. Run `argus` for a quick start, `argus help check`
for changes or `argus help scan` for the whole project.

## Choose what to check

Run these commands in the project you're editing.
Add `--tests=first` for a [short test plan](local-tests.md), `--tests` for
the full list or `--html review.html` for an
[offline report](offline-report.md). Choose a new filename and keep it private.

To copy a command from the console, open a project and expand
**Check changes before opening a PR**. Choose **What to check locally**.
Pick **Offline report**, **Test list** or **Agent task**. Copy the command
and run it in your checkout. This choice doesn't change a GitHub review.

| What to check | Command | What's included |
| --- | --- | --- |
| My edits | `argus check` | Staged and unstaged edits to tracked files |
| My next commit | `argus check --staged` | Changes from HEAD to the staging area |
| Edits since staging | `argus check --unstaged` | Changes from the staging area to the working files |
| Last commit | `argus check --base HEAD~1` | Changes since the commit’s first parent |
| Branch commits | `argus check --base main` | Committed changes since the branch split from main |
| Branch plus my next commit | `argus check --base main --staged` | Branch commits and staged changes |
| Branch with work in progress | `argus check --base main --worktree` | Branch commits, staged changes and unstaged edits |
| The whole project | `argus scan` | Files at HEAD. Add `--staged` or `--worktree` to include edits. |

**No changes?** After you commit, `argus check` can be empty. Try the
last commit or the branch comparison. For a first commit or a shallow
checkout with no parent available, use `argus scan` to see the project
at that commit. If you see **Staged and edited again**, check
[the staged version](#preview-a-branch-before-committing) before committing.

For a PR in Argus, copy the [exact commit comparison](#check-the-commits-from-a-pr).
After a fix, [check the findings again](#follow-up-on-review-findings)
with `argus check --plan plan.json`.

New files appear after `git add`. A file marked with `git add -N` appears
in the working changes and stays outside the staged comparison. Files
outside Git stay out of scope. A local branch or commit works in place of
`main`. Argus never fetches a missing or stale reference.

If you have test results for the selected snapshot, add
`--coverage coverage.xml` to either command. [Import test coverage](test-coverage.md)
explains how to combine LCOV, Cobertura, coverage.py JSON and Go reports.
To find [tests that reached an edit](test-coverage.md#which-tests-reached-my-edits),
use a report with pytest-cov contexts or a separate report per test file.

## Find tests, inspect code or export results

| Task | Example |
| --- | --- |
| <a name="choose-tests-to-run-first"></a>[Pick tests for an edit](local-tests.md#choose-tests-to-run-first) | `argus check --tests=first` |
| <a name="lost-test-links"></a>[Trace a test link that disappeared](local-tests.md#lost-test-links) | `argus check --staged --tests` |
| <a name="find-where-to-add-tests"></a>[Find missing tests across the project](local-tests.md#find-where-to-add-tests) | `argus scan --tests` |
| <a name="open-an-offline-report"></a>[Browse changes and save a checklist](offline-report.md#open-an-offline-report) | `argus check --html review.html` |
| <a name="compare-scans-across-a-branch"></a>[Compare the whole project with your branch point](offline-report.md#compare-scans-across-a-branch) | `argus scan --base main` |
| <a name="try-a-file-rename"></a>[Check for broken imports after a move](offline-report.md#try-a-file-rename) | `argus check --staged` |
| <a name="preview-review-context"></a>[See related code and tests](offline-report.md#preview-review-context) | `argus check --html review.html` |
| <a name="see-which-edits-reviewers-read-together"></a>[See which edits reviewers read together](offline-report.md#see-which-edits-reviewers-read-together) | `argus check --staged --html staged.html` |
| <a name="read-the-report"></a>[Understand gaps and warnings](offline-report.md#read-the-report) | `argus check` |
| <a name="use-in-an-editor-or-script"></a>[Read JSON fields and exit codes](local-output.md#use-in-an-editor-or-script) | `argus check --json` |

## Prepare a review for your coding agent

Run `argus check --staged --task` to review the next commit. Read the
output, then paste it into a coding agent with access to the same
checkout and the Argus CLI. **Argus doesn't start the agent.** Only
share tasks with tools you trust with this project.

| What to review | Run |
| --- | --- |
| Changes made since staging | `argus check --unstaged --task` |
| The last commit | `argus check --base HEAD~1 --task` |
| The branch and uncommitted edits | `argus check --base main --worktree --task` |
| The project at the last commit | `argus scan --task` |

Each task covers up to 16 files. Argus tries to keep an edit and its
test together. Copy one task at a time, or
[filter the list first](offline-report.md#prepare-an-agent-task).
A task points to places to start reading. These can include changed
lines, a caller or test, and gaps in imported coverage. A scan uses
the current files Argus indexed. A fix plan limits the list to its
targets and gives the original and current line when known.

The task asks for a read-only review. It tells the agent to check the
two Git tree IDs before it starts and stop if the versions differ.
If they differ, run the original command again. The check verifies
the code versions only. It won't reread a private plan or coverage file.
The agent controls what it actually reads, runs or sends.

Tasks include paths and Git IDs. They omit source text, finding
descriptions and local report filenames. Argus skips ineligible changes
and some paths, including hidden files, with an exception for GitHub
workflow names. Review any [gaps](local-output.md#exit-codes) separately.

## Preview a branch before committing

Suppose you committed a cart change, staged a new price, then undid the
price change in your editor. Git still has the new price staged.

```sh
argus check --base main --worktree --html branch.html
argus check --base main --staged --tests
```

Open `branch.html` and expand **Staging details**. The price file appears
under both **Staged** and **Unstaged**. **No net change** means the file
matches the starting version again. The working comparison checks only the
cart change. The second command suggests tests for the cart and the staged
price. Run `argus check --staged` to see the next commit on its own.

A file can appear in several groups. Argus checks the final difference
once. The staging list includes paths whose changes cancel out, even
when the final comparison is empty. If you only request `--staged`,
Argus leaves later edits out of the report.

To check the whole project as you edit, run `argus scan --worktree`.
Add `--base main` to [compare full scans](offline-report.md#compare-scans-across-a-branch)
and find test links lost outside the changed files. Use `--staged` instead
of `--worktree` for the project as it would be committed.

## Check the commits from a PR

1. In **Open PRs**, find an unreviewed PR and choose **Check locally**.
   In a review preview or saved report, expand **Check these commits
   locally**. If the review linked tests to your changes, open **Tests
   for this PR** near the top instead. Other completed reports put the
   local command under **Revision and map**.
2. Select **Summary** and choose **Copy local check**. Run the
   command in that repository.
   An agent can use the same command. It reads the commits without
   switching branches, changing staged files or uploading code.
3. Check the file list, callers and suggested tests. Pick **Test list**
   or **Agent task** to copy a different command for these commits.
   For scripts, add `--json` to the summary command.

The command is `argus check --base B --head H`. The console fills in
the two full commit IDs. **B** is the target branch commit. **H** is the
PR commit. The comparison starts at their common ancestor, following
[GitHub’s three-dot comparison](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/proposing-changes-to-your-work-with-pull-requests/about-comparing-branches-in-pull-requests).
Later edits on the target branch stay out of the result.

Both commits and their shared history must be present locally. In a
shallow clone, Git may have both commits and still lack the branch point.
Fetch more history for both branches or use a full clone. Argus never
fetches missing history during a local check.

A saved report uses its original commits. The open PR list uses its last
refresh. The review preview checks GitHub again. To inspect the whole
repository at that PR commit, use `argus scan --head H`. Add `--base B`
to compare scans. Replace the letters with the actual IDs.

Use `--head` for a committed revision. It cannot be combined with local edits.
`--head` requires a full 40- or 64-character commit ID. Branch names,
short IDs and tag objects don’t qualify. Git must have the commits and
enough history to find one merge base. If your checkout is missing them,
update it through your normal trusted workflow. Argus never fetches them
or substitutes your current branch. Reinstall the CLI if it predates
`--head`.

### Understand a skipped file

Use **Summary** for the reviewed commits. Look for the path and the
reason beside it. The CLI can identify an unavailable file or a
[privacy check](evidence.md#why-part-of-a-file-can-be-missing). The
number after a path can point to the beginning of a hidden block.
Read that section in your local diff. Keep private values out of PR
comments. A missing reviewer response only appears in the online
report, since the local command never calls the review service.

### Test the latest push

Open [**Since the previous review**](review-workflow.md#after-another-push)
and choose **Copy test command**. Run it in your checkout to list tests
for the difference between the two reviewed commits, including edits
you undid. The command uses the earlier PR commit as `--base`, the newer
one as `--head` and adds `--tests=first`. It doesn't run the tests.
For the full list or an older CLI, change `--tests=first` to `--tests`.

For the full PR, open **Tests for this PR** or **Check these commits
locally**. Choose **Test list** and **Copy test command**. The review
suggests tests from a sample of files it saw. The local command checks
the repository again and can find other links.

## Follow up on review findings

1. In Argus, open [**Plan fixes**](review-workflow.md#plan-fixes), choose
   findings and select **Save plan**. On GitHub you can also expand **Check
   locally** in an eligible completed report and save its JSON. That block
   covers the locations shown at review time. Check for newer replies first.
2. From the same project, run `argus check --plan /path/to/plan.json` using
   the file you saved. Keep it outside the repository to avoid committing
   project details. This command includes later commits and staged and
   unstaged changes to tracked files.
3. Check the behavior at the listed locations and run the relevant tests.
   Repeat the command after editing. Argus leaves the plan, index and
   GitHub discussions unchanged.

| Result | What to check |
| --- | --- |
| Same line | The original text still lines up. A fix may be in a caller or dependency. |
| Same text now at another line | Follow the new line number. Earlier additions or removals shifted it. |
| Line edited or removed | Inspect the replacement or deletion. A changed line cannot establish that the issue is fixed. |
| File removed or renamed | Follow the move manually. Argus will not guess a new file. |
| Could not verify | Check the original line, file type and size. This counts as a gap. |

Git aligns unchanged lines by their text. Repeated lines can be ambiguous.
Test and caller routes start at the selected files, including files with
no edits. Other local checks still cover the whole comparison.

The reviewed commit must be available locally in this branch's history.
After a rebase or force push, use a review of the new revision. Argus does
not fetch old commits or read a remote URL to identify the project. Plans
are limited to 100 locations and 128 KiB. Summary-only and incomplete
GitHub reports omit the plan. It also stays out if adding it would
displace findings or links.

## Local data and limits

Argus reads local Git metadata and files into a temporary repository. It
borrows existing Git objects and removes the temporary directory on exit.
There are no model calls, tests, hooks, custom clean filters, remote
operations or writes to the original index. An abrupt process kill can leave
temporary data. Use a private temporary directory on a trusted machine.

Working comparisons keep sparse entries, submodule pointers and files with
custom Git filters at their staged versions. For filters such as Git LFS,
stage the intended edits with your normal tooling and choose `--staged`.
The local snapshot ignores global Git configuration. Stage first when line
endings depend on a global setting. Resolve merge conflicts before running
a working comparison. Git metadata is bounded at 32 MiB per command.
`--base` requires locally available commits with one unambiguous merge base.

This tool makes no semantic AI judgment. A live PR review checks project
rules, revision authorization, provider findings and
GitHub discussions separately.
