# Which tests should I run?

Use [Argus locally](local-check.md#install-once) to get a test plan.
Argus follows links in the code. It doesn't run tests.

- [Start with tests for this change](#choose-tests-to-run-first)
- [Try a call written for the old code](#what-to-test)
- [Check a link that disappeared](#lost-test-links)
- [Find gaps across the project](#find-where-to-add-tests)
- [Compare with tests you actually ran](test-coverage.md)

## Choose tests to run first

Use `--tests=first` for a short list. Use `--tests` for every candidate
and the path from each test to the code. Both skip history and reviewer
excerpts. They keep the same review gap detection.

```sh
argus check --tests=first
argus check --staged --tests=first
argus check --plan plan.json --tests
```

Suppose you changed three checkout calculations and updated a tax test.
An existing amount test reaches the same code. Try both to check that the
older expectation still holds. One checkout test links to the other two edits.

```text
Tests to run first  ·  3 of 3 candidates
  1. tests/tax.test.ts  ·  changed test  → src/amount.ts
  2. tests/checkout.test.ts  → src/delivery.ts + 1 more
  3. tests/amount.test.ts  ·  unchanged test → src/amount.ts
```

The short list shows up to eight tests. It starts with the first round
from `--tests` and can include up to two unchanged tests that link to the
same edits as changed tests. Each suggestion uses a current path to a
different edit. Argus leaves out links it found only in the old code or
only through Go embedding when choosing these extra tests. In the offline
report, choose **Try 1 unchanged test** or **Try 2 unchanged tests** to
inspect them. A fix plan keeps its own order.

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
output it asserts. The [offline report](offline-report.md#open-an-offline-report) labels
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

In an [offline report](offline-report.md#open-an-offline-report), choose **View test order**.
Open a test to follow its links, then **Save checklist** for a copy in that
order. The file picker keeps all candidates. **No nearby static test** shows
unmatched paths. The order panel usually stays hidden for a single match
with no alternatives or a change entirely outside the map.

**Go embed only** means every mapped test path passes through Go's
compile-time packaging step. For example, a Go test may load a script
without running it. Look under **Recorded tests** for browser tests
that reached the script, if your results identify them.

### What to test

Run `argus check --tests=first`. If a change could affect an existing
caller or saved data, look for a suggestion like this.

```text
What to test  ·  delivery.ts:3
  Required properties on one TypeScript interface 1 → 2
  Type-check an object built by an existing caller. Try it with and without the newly required properties.
```

Start with a caller that still builds an object with one property. Check
where it gets the new value. If old data still arrives, try reading it
too. In an HTML check, choose **Show the edit**. When preparing a
`--task`, Argus keeps this idea with the file it concerns.

Argus compares the same declaration in two screened versions of a file
and suggests at most one check. It looks for the following changes.

| Source | What Argus counts |
| --- | --- |
| Go | Fixed parameters on exported functions and methods, or named JSON tags on exported struct fields |
| Python | Fixed parameters with and without defaults, including declared method parameters |
| JavaScript | Named parameters on simple functions and arrow functions |
| TypeScript | Argument positions through the last required parameter on an export, or required properties declared by an interface |

The counts describe source code. A wrapper can supply arguments and a
custom encoder can change the JSON. Try a real input before concluding
that anything broke. This comparison skips large or ambiguous declarations,
new files, removals and restricted content. A check against a saved fix
plan focuses on existing findings and skips this comparison.

## Lost test links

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
on a committed branch, [compare the full scans](offline-report.md#compare-scans-across-a-branch).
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
