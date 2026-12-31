# Plan a change with Repository scan

Use **Repository scan** before opening a PR. It looks across the saved default branch for files that depend on your change, potential tests, import loops and repeated code. It uses the full eligible [code map](codemap.md), including entries outside the interactive map sample. It runs locally on the Argus service and uses no model credits.

In a local checkout, you can scan before committing. To see whether a
change broke a test link in another file, run the following.

```sh
argus scan --base main --worktree --html branch.html
```

Open the [offline report](offline-report.md#compare-scans-across-a-branch)
and choose **Lost test links**. The scan includes tracked edits. Use
`--staged` in place of `--worktree` to preview your next commit, or omit
both to compare only committed files. The saved service map stays unchanged.

For a single snapshot, run `argus scan` at HEAD or [select a commit](local-check.md#check-the-commits-from-a-pr)
with `--head`. Add [coverage from the same files](test-coverage.md) to see
which lines your tests missed. Use [`argus check`](local-check.md) to
focus on the files you changed.

## Compare scans

In **Repository scan**, look for **Since** and the earlier commit. Choose
**Compare scans** to see which files changed, gained or lost a test link,
or have a different number of direct callers.

1. Set **Change** to **Lost test link**. Argus groups files by a missing
   step on an earlier path from a test. A file marked **Unchanged code**
   has the same contents at the same path in both maps.
2. Check the two files under **Missing connection**. In the sample project,
   `service_test.go` stopped calling `render.go`. The renderer didn't
   change. Searching for the test also finds the files affected by that step.
   Links open today's code. If an earlier caller is absent, Argus shows
   only the file it used to call.
3. Select files and choose **View plan** to find current callers and
   possible tests. [Import local results](#use-local-test-results) to
   see which lines actually ran.

**Lost test link** means the map no longer shows any route from a test.
A longer route still counts. **Gained test link** means a first route
appeared. A new file has no earlier result to compare. Both counts skip
links that only package a file with Go embedding. Argus hides both counts
if either map is incomplete. A lost link alone can't prove a drop in coverage.

Argus compares consecutive distinct default-branch maps automatically.
The first map starts the comparison. Building the same commit again keeps
the result. A PR can refresh the default branch, but proposed code never
becomes either side of this comparison. A map can span several merges.

If **Compare scans** is missing, there may be no earlier compatible map
or no current files to list. Branch, visibility and fixture changes start
over. A file that disappears from the scan may have moved or fallen outside
the scan. Argus recognizes a move only when the old and new files have
identical contents, the same parser and role, and one unambiguous match.
Use the [local comparison](offline-report.md#compare-scans-across-a-branch)
to choose specific commits or see earlier names.

## Where to add tests first

Open **Repository scan → Check tests**. Start with the first file.
Inspect the suggested caller or follow a test link to see what the
test asserts. Select the file and choose **View plan** for more paths.
To try this with sample data, look for `src/receipts/render.go`.

Argus uses this order. Each file appears once.

1. **Measured misses.** If you [open local results](#use-local-test-results),
   a missed line or block comes first even when a test imports that file.
2. **Lost test links.** A [branch comparison](local-tests.md#find-where-to-add-tests)
   can show a path that existed at the branch point. A lost link still
   appears when the supplied tests recorded some execution. You can also
   check for lost links [before committing](local-tests.md#lost-test-links)
   and in [PR reports](review-workflow.md#lost-test-links).
3. **No test link.** Check files with at least three recent edits or three
   direct callers outside tests.
4. **Go embed only.** The same thresholds apply when every mapped test
   path includes Go packaging. Check the behavior at runtime.
5. **Distant test.** The same thresholds apply if the shortest path to a test
   takes more than three links.

The last three groups cover files without matching measurements. Within
each group, Argus orders by most [recent edits](#find-files-that-change-together),
then most callers, then path. The list guides investigation. A test link
cannot prove execution, and execution cannot prove a useful assertion.

To change the caller threshold or distance, choose **Test list → By callers**.
That view uses only the graph. Return to **Priorities** for the combined list.

## Use local test results

1. Check out the commit shown above the scan. Run your normal tests with
   coverage on that revision.
2. Run `argus scan --coverage coverage.xml --json > scan.json` with the
   path to your [coverage report](test-coverage.md#report-formats). Choose a
   new output filename. Shell redirection replaces an existing file.
3. In **Check tests → Priorities**, choose **Use local test results**,
   select the JSON file and choose **Show results**. Follow **See line**
   to inspect the first available miss on GitHub.
4. If the reports [identify individual test files](test-coverage.md#which-tests-reached-my-edits),
   choose **Recorded tests**. Search by source or test path. Expand a test,
   then follow its first hit to GitHub. **All files** lets you explore
   the same connections from either end.
5. Choose **Remove results** to return to the static list.

The browser checks the full scan commit. It cannot verify which revision
produced the original counters. Use a CLI scan up to 24 MiB. For a larger
scan use the [offline HTML view](offline-report.md#open-an-offline-report).
Only measurements for visible source files can affect this list. The page
uses its saved map and edit counts even when the CLI used a different
history depth or included a branch comparison.

The file stays in this tab. Loading results sends no request to Argus,
stores nothing in the project and leaves downloads and checks unchanged.
Reloading or switching projects clears the local results. A report with
only hits can remove a static suggestion even if the suite measured just
part of that file.

## Find tests for a change

1. Open **Repository scan** and choose your project. If there is no baseline, choose **Build code map**, wait for the update to finish and return to the scan.
2. Check the branch, commit and age above the report. Rebuild the map if you need a newer revision. The scan describes that commit. It cannot see local edits or files introduced only on a PR.
3. Filter **All files** by part of a path. Open **Direct test** or **Test in 2 links** to follow a shortest path from a test. Even a route longer than six links is available here. Opening it leaves your plan unchanged.
4. Select up to 32 files and choose **View plan**. Selections survive filtering and pagination. Start with the test files, then check callers for changes in behavior. Adjust **Search depth** from one to six links. The default is three. **Download plan** saves the selected paths, potential tests and caller routes as JSON.

For example, a change to `lib/price.ts` might give this route.

```text
tests/cart.test.ts → lib/cart.ts → lib/price.ts
```

The cart test depends on a file that uses the price calculation. Open the links to check the exact revision on GitHub. Check the assertions and run the test in your environment. If the test only checks an empty cart, add a case that actually exercises the new price.

A path can cross languages. For example, a Go package can embed an HTML page that loads a stylesheet.

```text
site_test.go → site.go → web/home.html → web/theme.css
```

If every path passes through Go embedding, Argus shows **Go embed only**.
The Go test may only check that the page loads. Check the rendered page
as well when changing its styles.

Argus follows imports, code references, embedded files and [Node.js script launches](codemap.md#nodejs-script-launches). It chooses one shortest route per dependent across your selection, even if several selected files share a test. A selected test also appears in the plan. A **caller** here means a file that depends on another file. The scan cannot establish that a particular function runs.

## Find files that change together

Open **Often edited**, select a file, then choose **View plan**. For
example, a browser test may have changed in four of the last five edits
to the checkout page. Look for it under **Often changed together** even
if there is no import route. Check what the test actually exercises.
Select **Add to plan** to include the file and find any further callers.
If a route already reaches a file, you see that route only.
The download keeps `historySuggestions` separate from `candidateTests`.

Argus compares up to 64 commits with their first parent. A merge counts
once. The root commit has no parent to compare. Changes to more than 32
paths are skipped, including formatting sweeps. Counting stops when the
file was created or replaced with a different type. Renames start over.

- A file needs at least three edits. The bar compares its count with
  the most frequently edited file in this view.
- A pair needs at least three shared edits, at least half the edits to
  the file in question and a quarter of the edits to the other file.
  This reduces suggestions for files that change on almost every commit.
- **Often edited** includes every eligible file with at least three edits.
  A scan samples up to 24 pairs of files that changed together. A single change
  gets up to eight suggestions, at most three per edited file.

**No history view?** A standalone map refresh fetches one revision.
A PR review can add aggregate counts to the saved index for that exact
base. Small projects, shallow clones and resource limits can also leave
no matches. Run [`argus scan`](local-check.md) in a checkout with history
to check locally. This feature never runs an extra fetch.

## Find maintenance work

| View | What makes an entry appear | Next step |
| --- | --- | --- |
| **All files** | All eligible source and test files, ordered by direct callers outside tests | Check shared files before changing a contract. |
| **Check tests** | [Test priorities](#where-to-add-tests-first) from edit history, callers, test links and optional local measurements | Check missed locations and nearby tests. Choose **By callers** to adjust both limits. |
| **Import loops** | Two or more non-test files can all reach one another through imports | Follow the example loop. Review the full group before moving a shared dependency. |
| **Identical files** | Two or more non-test files of at least 256 bytes have identical Git contents | Check whether they should change together. Independent copies can be intentional. |
| **Often edited** | Repeated changes on the saved branch | Review files that change together, especially tests outside the import graph. |

Each loop group shows a single route, which can be shorter than the group. Searching a group filters its member list and preserves the route for context. **Download JSON** includes the full example route and membership even when the page shows a shortened preview.

## Understand the limits

- Expand the file count to see indexed entries, exclusions, skipped entries and unresolved imports. Check warnings for partial parsing and tentative links. The scan leaves tentative links out of routes.
- [Supported languages and limits](codemap.md#coverage-and-limits) apply. The scan leaves out manifests, paths excluded by the [review evidence filter](../internal/briefing/filter.go) and project fixture patterns. It discards links through excluded files. A map can include files that the scan omits.
- Test detection uses the map's [language and filename conventions](../internal/codemap/test_paths.go). Dynamic dispatch, unsupported file types, generated code and tests in another repository can escape the map. No test runs during the scan. Missing test links cannot establish missing coverage.
- A missing or stale index requires a matching map rebuild. A refresh after a change to the branch, map revision or project settings starts a new scan and clears the plan.

## What leaves the service

Opening the page reads the saved map through an authenticated request. The scan creates no review run, comments, check or memory. Filters, file selection and change planning work in the page. Opening a source link takes you to GitHub. Downloads include repository paths and relationships. Keep these files with the project.

The scan export identifies files by their zero-based position in the alphabetical `files` array. The `callers`, `testPriorities`, `cycles[].members`, `cycles[].route` and `copies` arrays use those positions. The plan export expands paths so another tool can read it independently. Both exports are versioned. Neither contains source code, symbols or Git blob IDs.

When present, `changes.base` is the earlier commit and `changes.rows`
lists differences. Both `file` and `earlierCaller` use positions in the
**current** scan. Zero is a valid position. `kind` is `new`, `edited` or
`moved`. An omitted kind means the contents and path stayed the same.
The row's test role, distance and caller count describe the earlier map.
Omitted counts are zero. New files have no earlier measurements.
