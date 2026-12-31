# Check a change before opening a PR

Use `argus check` to find affected tests, see which callers need attention and
spot files a live review could miss. It works offline. You need Git and a
local checkout of the project you're changing. There is no setup in GitHub.

## Install once

From a trusted Argus checkout, use the Go version in [go.mod](../go.mod).
Run `go install ./cmd/argus`. Add the [Go install directory](https://go.dev/doc/tutorial/compile-install)
to your PATH if necessary. Run `argus --help` to confirm the installation.

## Choose what to check

Run these commands in the project you're editing. Start with `argus check --tests`
to find [tests for your changes](#choose-tests-to-run-first).

| What to check | Command | What's included |
| --- | --- | --- |
| My edits | `argus check` | Staged and unstaged edits to tracked files |
| My next commit | `argus check --staged` | Changes from HEAD to the staging area |
| Edits since staging | `argus check --unstaged` | Changes from the staging area to the working files |
| Branch commits | `argus check --base main` | Committed changes since the branch split from main |
| Branch plus my next commit | `argus check --base main --staged` | Branch commits and staged changes |
| Branch with work in progress | `argus check --base main --worktree` | Branch commits, staged changes and unstaged edits |
| The whole project | `argus scan` | Files at HEAD. Add `--staged` or `--worktree` to include edits. |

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
Add `--base main` to [compare full scans](#compare-scans-across-a-branch)
and find test links lost outside the changed files. Use `--staged` instead
of `--worktree` for the project as it would be committed.

## Check the commits from a PR

1. In **Open PRs**, find an unreviewed PR and choose **Check locally**.
   In a review preview or saved report, expand **Check these commits
   locally**. Completed reports put this under **Revision and map**.
2. Choose **Copy local check** and run the command in that repository.
   An agent can use the same command. It reads the commits without
   switching branches, changing staged files or uploading code.
3. Check the file list, callers and suggested tests. Add `--tests` for
   just the test plan, `--json` for scripts or `--html review.html` for
   an offline report.

The command is `argus check --base B --head H`. The console fills in
the two full commit IDs. **B** is the target branch commit. **H** is the
PR commit. The comparison starts at their common ancestor, following
[GitHub’s three-dot comparison](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/proposing-changes-to-your-work-with-pull-requests/about-comparing-branches-in-pull-requests).
Later edits on the target branch stay out of the result.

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

### Test the latest push

Open [**Since the previous review**](review-workflow.md#after-another-push)
and choose **Copy test command**. Run it in your checkout to list tests
for the difference between the two reviewed commits, including edits
you undid. The command uses the earlier PR commit as `--base`, the newer
one as `--head` and adds `--tests`. It doesn't run the tests.

For the full PR, use **Copy local check** under **Revision and map**.

## Choose tests to run first

`argus check` suggests a starting order. For just the test plan, use
`--tests` with any change scope. The focused view skips history and
reviewer excerpts. It keeps the same review gap detection.

```sh
argus check --tests
argus check --staged --tests
argus check --plan plan.json --tests
```

Suppose you changed three checkout calculations and updated a tax test.
The tax test reaches one calculation. The checkout test reaches both of
the others. Start with those two, then use the remaining suggestions to
check scenarios the first tests might miss.

```text
Tests to run first (2 of 3)
  1. tests/tax.test.ts  ·  changed test  ·  1 linked file
     tests/tax.test.ts → src/amount.ts
  2. tests/checkout.test.ts  ·  2 linked files
     tests/checkout.test.ts → src/delivery.ts
     tests/checkout.test.ts → src/total.ts

Other tests to consider (1)
  tests/amount.test.ts → src/amount.ts
```

1. Run the suggested files with your project's test runner. Changed tests
   come first. With `--plan`, Argus targets the selected finding locations,
   even when the files are unchanged.
2. Check any unmatched paths. Argus distinguishes removed files, filtered
   paths, other files outside the map, files with no known test and files
   more than three links from a test. For example, Argus skips files named
   `snapshot.go` when looking for tests. You can still review the diff.
   A previous route can still suggest a useful test after a deletion.
   Only tests present in the current map appear in the suggested run order.
3. Run your usual full suite before merging. Static routes cannot tell
   whether an assertion covers the changed behavior. To see which lines
   ran, add [your coverage report](test-coverage.md).

When a test starts a [Node.js program](codemap.md#nodejs-script-launches),
the command can show where the new process starts.

```text
  1. test/command.test.cjs  ·  1 linked file
     test/command.test.cjs  launches → cmd/cli.mjs  imports → lib/format.mjs
```

Here a change to `format.mjs` suggests the command test. Check the
output it asserts. The [offline report](#open-an-offline-report) labels
each step in the suggested route, including imports, code references and
embedded files. Select a filename to inspect it.

For example, if a Go test calls `cart.Total()`, Argus can follow a
helper that created `cart` to find the right `Total` method.
[Possible Go links](codemap.md#coverage-and-limits) stay out of the
order when several files could supply the same method.

**How the order works.** Argus looks for the nearest tests within three
static links. Among those it favors the test that reaches the most files
still waiting for a match, breaking ties by path. Each matched file appears
once in the first group. A test may reach other files too. This heuristic
doesn't predict failures, runtimes or the smallest possible set. After
100,000 link visits Argus keeps a nearest test per file and flags the
limited search for alternatives.

In an [offline report](#open-an-offline-report), choose **View test order**.
Open a test to follow its links, then **Save checklist** for a copy in that
order. The file picker keeps all candidates. **No nearby static test** shows
unmatched paths. The order panel usually stays hidden for a single match
with no alternatives or a change entirely outside the map.

**Go embed only** means every mapped test path passes through Go's
compile-time packaging step. For example, a Go test may load a script
without running it. Look under **Recorded tests** for browser tests
that reached the script, if your results identify them.

### Lost test links

Run `argus check --tests` after moving a file, changing an import or
deleting a test. An example result might look like this.

```text
Lost test links  ·  2 files  ·  1 outside the diff
  The map no longer shows a test path. Actual coverage may be unchanged.
  Before  ·  cart.test.ts → cart.ts → price.ts
  Before  ·  cart.test.ts → cart.ts
```

The earlier test reached two files. Check whether another test still
exercises the price calculation. Argus can match a moved file when
the contents are identical and there is only one possible match.

In `argus check --html review.html`, choose **View lost test links**
to filter the affected files. Short examples show the path before
your change. The checklist keeps the current names. For longer paths
on a committed branch, [compare the full scans](#compare-scans-across-a-branch).
For scripts, filter `checks` by `kind` equal to `test_link_lost` in
`argus check --json`.

## Find where to add tests

Use `argus scan --tests` to find files that deserve a closer look across
the repository. Add a [coverage report](test-coverage.md) from the same
commit to see where the suite missed code. Add `--base main` to include
files that lost a test link since your branch split from main.

```sh
argus scan --tests
argus scan --tests --base main --coverage coverage.xml
argus scan --base main --coverage coverage.xml --html testing.html
```

For example, suppose an order test imports the tax calculation, but
never reaches its rounding branch. A second file lost a test when the PR
deleted a checkout test. The scan can show both.

```text
Where to check tests first (2)
  1. tax.ts  ·  Missed line 17  ·  3 recent edits
     Check assertions  ·  order.test.ts → tax.ts
  2. price.ts  ·  Lost test link  ·  No matching measurement
     Earlier test path  ·  checkout.test.ts → price.ts
```

Try the rounding case first. Then check whether a replacement test still
exercises the price calculation. A lost link alone cannot answer that.

A regular scan previews three priorities. `--tests` shows the first eight
with suggested next steps. Open **Test priorities** in the HTML report
to inspect the [full order](repository-scan.md#where-to-add-tests-first)
and **Save checklist** to keep the filtered list in that order. The scan
uses edit history when available. Neither command runs tests.

## Open an offline report

Run one of these commands in your project. Choose a new output filename.

```sh
argus check --html review.html
argus check --staged --html staged.html
argus scan --html scan.html
argus check --plan /path/to/plan.json --html follow-up.html
```

Open the resulting file in a browser. It works offline, with no server or
account. You can also copy a command from a project's **Check changes before
opening a PR**, **Repository scan** or **Plan fixes** in the console.

1. Start with **To check**. It can include related files outside your edits.
   For example, deleting a module can leave an unchanged caller importing it.
   Choose **All paths** to search across the whole change report.
2. Select a path. Follow the links to tests, callers and dependencies.
   In a repository scan, **Nearest test path** shows how an indirect
   test reaches the file. A direct test appears under **Direct tests**.
   Argus labels routes found in the previous revision. Use **Back** to
   return to your file and filters. In a long list, filter callers or tests
   by a piece of the path.
3. In the file list, move with the arrow keys. Press **V** to toggle
   **Viewed**. **Hide viewed** narrows the list. These marks reset on
   reload and never update GitHub or confirm a fix.
4. **Save checklist** downloads the paths in the current filter across all
   pages, including their marks and checks. Clear filters first to include
   everything.

The report is a snapshot. Run the command again after editing. The CLI
creates a new file with owner-only permissions on Unix and refuses to
overwrite existing files. Use `--html -` for standard output. Choose either
`--html` or `--json`. Both respect `check --fail-on-gaps`.

**Keep exports private.** HTML, JSON and checklists can contain paths,
relationships, Git IDs and review locations. They omit source text. Save
them outside the checkout or remove them before staging unrelated files.
Open only HTML you generated or trust. The interactive report runs embedded
JavaScript. Without scripts you can still read the text summary.

## Compare scans across a branch

Suppose you moved the checkout tests. Did an unchanged pricing module lose
its only test link? Run this on the branch with your committed changes.
Replace `main` with a local branch, remote-tracking ref or commit.

```sh
argus scan --base main --html branch.html
```

Argus scans every eligible file twice, once at the branch point (the Git
merge base) and once at the selected commit (HEAD by default). Later changes on main stay out of the
comparison. To include edits on your branch, add `--staged` for the next
commit or `--worktree` for all tracked edits.

1. Open **Lost test links**. Follow the earlier route from the test to
   the affected file. For example, `cart.test.ts → cart.ts → price.ts`
   suggests where to look for the missing scenario. Check whether a
   replacement test covers it. **Gained test links** shows the reverse.
   Both filters require a matching source file in both scans.
2. Expand **Maintenance checks**. Every [loop, copy group or shared
   file](repository-scan.md#find-maintenance-work) counts once. A group
   with no earlier members of that type is **newly seen**. A group that
   overlaps an earlier group has the **same** or **changed** members.
   A different example loop through the same files leaves membership unchanged.
3. Use **Affected files** for files with these differences, or **Indexed
   files** for the full current scan. **Earlier only** lists groups with
   no matching members at the selected commit, even when every file disappeared.

Paths match exactly. Argus also pairs one removed file with one added
file when their contents, parser and test role match uniquely among
unpaired indexed files. Edits during a move, ambiguous copies and incomplete
maps can look like new or missing groups. Verify any apparent fix.
Test links are static. Imported coverage applies only to the selected commit.

For a short terminal summary, omit `--html branch.html`. Use
`argus check --base main` for a preview focused on the PR diff.

## Try a file rename

Suppose `src/total.ts` imports `./round.js` from a TypeScript source file.
You rename `src/round.ts` to `src/money.ts` and stage the move.
Run `argus check --staged`. Part of the output might look like this.

```text
What to check (2)
  src/total.ts → src/round.ts
    A relative import still names a removed module. Check its new path or replacement.
  src/money.ts
    No static path from a test. Check behavior in a targeted test.

Tests to consider (1)
  tests/total.test.ts → src/total.ts → src/round.ts  ·  previous revision
```

1. Update the import in `src/total.ts`. Run `argus check` to check the working files.
2. Run `tests/total.test.ts` with your project's own test runner.
3. Stage the corrected import. Repeat `argus check --staged` to verify the next commit includes it.

The previous route explains why a surviving test may still matter after a
deletion. Each route belongs to one revision. Argus prefers a route in the
proposed files and searches up to three links away. Static links suggest
where to test. They cannot establish which behavior a test exercises.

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

## Preview review context

Run `argus check --staged` after staging a change. In this example, one
price edit brought in the checkout caller, a test, a nearby guide and a
pricing document. The numbers after each path are inclusive line ranges
in the selected revision.

```text
Context preview  ·  Parallel passes 1/1  ·  6 searchable files
  4 files outside your edits  ·  Code 1  ·  Tests 1  ·  Docs and guides 2
  Edited code    shop/price.ts:1
  Related code   shop/checkout.ts:1-2  ·  Linked to an edit
  Test           tests/cart.test.ts:1-2 → shop/checkout.ts → shop/price.ts
  Guidance       shop/AGENTS.md:1-2
  Documentation  docs/pricing.md:1-2  ·  Matching names or words
```

The arrows show [how the test connects to the edit](briefing.md#how-argus-finds-tests).
Here, the test uses the checkout code, which uses the price. The preview
can also include files that share names or words with the change, or that
people often edit together. A file link alone can't confirm test coverage.

To see the full sample, run `argus check --staged --html review.html`.
Open **Context preview** or **Review groups** and choose **Show other
files**. The list excludes every edited path, even one assigned to a
different group. Each file appears once.

Open an edited file and expand the excerpts under **Review input preview**
to see the other files that could accompany it. Select a file to see its
line ranges, or follow a test link. **Back** restores your filters.
**Save checklist** includes the ranges and links for visible files.
The report contains no source text.

**More places to inspect** suggests related code and tests beyond the
sample for each pass. Choose **Show more locations** in the HTML report
to browse them. These suggestions don't count as excerpts or coverage.
They can include unrelated code with a similar name.

Choose **Copy location** on a suggestion or excerpt to copy a reference
such as `shop/checkout.ts:86`. For a range, this uses its first line.
If the browser blocks copying, the report shows the reference to copy by hand.

Check the listed ranges if a requirement seems easy to miss. Keep
[project guidance](briefing.md#project-guidance) near the code it describes
and use the names of affected functions in relevant docs. A newly edited
guide goes into the change itself.

The preview samples the first three parallel passes with the local map and
the automatic selector. It shows candidates before a provider can ask for
more context. A live review can have different pass boundaries, project
exclusions, map hints or space reserved for history and discussions.
Missing optional context leaves the review gap exit code unchanged.

## See which edits reviewers read together

Run `argus check --staged --html review.html`. Open **Review groups** when
the report predicts multiple parallel passes or a pass that must skip
optional excerpts. A pass is the set of edits assigned to reviewers together.

Suppose a PR changes `price.ts` and the checkout code that imports it.
If the edits fit together, Argus tries to keep them in the same pass.
If they split, choose **Show across passes**. Open the checkout file and
follow **Depends on** to `price.ts`. **Back** restores your previous list
and filters. Saving the checklist includes estimated pass numbers for the
visible files.

The link count uses up to 512 direct relationships between changed files
in the local map. Both files must have one pass each. A file split into
sections appears in each of its groups. Only the first three passes get
an excerpt preview. **No excerpt preview** means no sample is available.
The report separately flags passes that skip excerpts after screening or
because a large deletion needs the space. Live grouping can differ with
project settings, a different target branch or retries. See
[how Argus assigns edits](evidence.md#which-edits-go-together).

## Read the report

- **Review gaps** point to binary files, unsupported types, size limits
  and changes withheld by the review filter. If you see a line number, inspect
  that line locally before sharing anything. An incomplete inventory stops
  a live review before model work. Some invalid paths cannot be displayed.
- **Review estimate** uses the [PR pass planner](evidence.md).
  Parallel passes account for the file list in the model response budget.
  The standard count uses the shared change size limit. Project exclusions,
  approval limits, regrouping, provider availability and budget can change
  the actual run. The preview cannot approve a merge.
- **What to check** flags a relative import or [web reference](codemap.md#coverage-and-limits)
  when the caller keeps the same path and the target was deleted with no
  remaining match. It also checks literal filenames in `//go:embed`.
  Removing one match from a directory or wildcard is insufficient evidence.
  Other checks include changed import groups, exact copies of at least 256
  bytes, removed tests and changes to test reach.
  A surviving subset of an old cycle or copy group stays out of this list.
  Review dynamic loading, aliases and moves manually.
- **Change history** suggests [files often edited together](repository-scan.md#find-files-that-change-together).
  For example, `tests/ui/purchase.cjs` may change alongside `src/checkout.ts`
  even if neither imports the other. Local edits use history up to HEAD.
  `check --base` stops at the merge base. A fix plan uses the reviewed
  commit. Change checks suggest paths present in both snapshots. Both
  scan modes show recent history for the files at the selected commit.
- **Repository scan** reports existing loops, copies and shared files with
  at least three direct callers outside tests and no test within three
  links. See [map coverage](codemap.md#coverage-and-limits). Use
  [Repository scan in the console](repository-scan.md) for an interactive
  plan on the saved default branch.

## Use in an editor or script

```sh
argus check --staged --json
argus check --base main --fail-on-gaps
argus scan --json
```

`--json` writes one versioned object to standard output. Errors go to
standard error. The default text view limits long sections to eight entries.
`check --tests` shows the complete candidate test list. `scan --tests`
focuses on the first eight files to check. Use these options separately
from `--html` or `--json`, which include the full suggested order.
JSON includes all results within the [analysis limits](briefing.md).
Treat reports as project data. They include paths and Git IDs.

| Field | Meaning |
| --- | --- |
| `version`, `scope` | Contract version 1 and the selected comparison |
| `coverage` | Optional [imported measurements](test-coverage.md#data-and-limits), with separate counts for recorded lines and Go blocks. |
| `head`, `baseCommit`, `mergeBase` | The selected commit (HEAD for local edits), resolved target commit and common ancestor. The last two appear with `--base`. |
| `workspace` | Included for `check` of all tracked edits and local branch previews or scans. `target` is `staged` or `worktree`. `committed` counts changes since the branch point with `--base`. Only `worktree` includes `unstaged` edits. `split` counts files edited after staging. `restored` counts paths matching the starting version again. Counts can overlap. |
| `workspace.files` | Up to 1,000 paths with their steps, prioritizing files edited after staging and restored files. `omitted` counts further paths. If `unavailable` is true, ignore all staging counts. The review and its gap status are independent. |
| `beforeTree`, `afterTree` | Compared tree IDs. Temporary trees can disappear when the command exits. |
| `review` | Inventory, pass estimates, up to 100 named omissions and examples of dependency or build changes. The `requirements` key keeps its existing name for compatibility. Absent for a scan or empty comparison. |
| `review.groups` | Optional parallel plan. Each `passes[].changes` list contains zero-based indices into `changes`. The optional `noExcerpts` reason is `screened` or `size`. Each `links` pair gives caller and dependency indices. `across` counts links crossing passes. `limited` flags an incomplete map or link sample. |
| `review.context` | Optional search count, limits and sampled passes. Each `excerpts` entry contains a kind, path and line range. An optional `reason` gives one match (`linked`, `between`, `test_link`, `together` or `text`). A `testRoute` lists the files from a selected test to one edit. Source text stays out of the report. |
| `review.context.passes[].suggestions` | Up to 12 optional places to check beyond this pass's sample. Each has a `kind` (`source`, `caller` or `test`), a `path` and a one-based `line`. |
| `review.context.files` | Distinct paths in the sample. `edited` counts changed paths with extra lines. `source`, `tests` and `docs` count other files. Absent if there was no search. |
| `followUp` | For `--plan`, the reviewed commit and findings in plan order. The `current` line appears only for `unchanged` and `shifted`. Other states are `edited`, `line_removed`, `path_removed` and `unknown`. |
| `changes` | Edited paths. For mapped files, `consumers` counts direct callers outside tests. `testDistance` counts links to the nearest test. Absent values mean zero or no known link. Deleted paths use the earlier map. |
| `changes[].testRoute` | One current route from a test to that edit within three links, when available. In plan mode, only selected targets qualify. A test may reach multiple edits. |
| `tests`, `callers`, `checks` | Each test or caller appears once with one route. A route marked `previous` comes from the earlier tree. Checks identify paths that need attention. |
| `testPlan.first` | Ordered subset of current tests. Each entry has a `path` and one of the shortest `routes` to each assigned file. A one-element route marks a targeted test itself. |
| `testPlan.steps` | Optional link labels for each matched target path in `first`. Each label explains one step in order, so a three-file route has two labels. Values are `imports`, `uses`, `embeds` and `launches`. |
| `testPlan.unlinked`, `testPlan.limited` | Reasons include `removed`, `path_filter` (a supported source path excluded from the scan), `outside_map`, `no_link` and `too_far` (with `distance`). The optional limit flag indicates reduced choice between nearest tests. |
| `map`, `files` | Map coverage and limits. `map.tentative` counts possible Go links left out of routes when nonzero. A full scan includes eligible files. Each `callers` index in a file points to a zero-based position in that list. |
| `testPriorities`, `files[].recentEdits` | A scan's ranked list of zero-based `files` indices, omitted when empty. An edit count is present for files with at least three edits in the sample. |
| `checks[].members` | For scan loops, every member as a zero-based `files` index. The example route uses `path` and `related`. |
| `checks[].status` | In `scan --base`, `new`, `changed` or `same` for each current group. |
| `comparison.before`, `comparison.earlier` | Branch point map counts and any changed or missing groups. Each group's `current` indices point into `checks`, starting at zero. An absent list means earlier only. |
| `comparison.moves`, `comparison.lost`, `comparison.gained` | Exact move pairs keyed by current path, and current paths that lost or gained a static test route. Empty collections are omitted. |
| `comparison.earlierSteps` | One step per dependency toward a former test. For a lost link, start at the prior name from `moves` or the same path, then follow the steps to the test. |
| `patterns` | Optional counts for recent commits compared, broad commits skipped, frequently edited files and pairs. `shared` counts joint edits. `limited` marks a shortened selection. |

The default exit code is 0 for a report. With `check --fail-on-gaps`, code 1
means an incomplete inventory, binary or withheld work, a filtered working
path or an unverifiable line in a fix plan. History hints, test suggestions
and dependency or build labels stay advisory.
Code 2 means invalid arguments or a failed command.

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
