# Find edits your tests missed

Run your normal test suite with coverage enabled, then give Argus the report
from that run. A [test path](repository-scan.md#find-tests-for-a-change) suggests
a test to try. An imported result tells you which lines or blocks that suite
reached. Read the assertions to see what the test actually checked.

```sh
argus check --coverage coverage.xml
argus check --coverage unit.info --coverage integration.info --html tested.html
argus scan --coverage cover.out --json
```

Use `check` for added and modified lines. It skips pure deletions, unchanged
moves and mode changes. With a [fix plan](local-check.md#follow-up-on-review-findings),
it checks edits in the selected finding files. Use `scan` for all recorded
locations across the selected project. Both commands limit measurements to eligible
[code map](codemap.md#coverage-and-limits) source files and exclude recognized
test files.

**Match the snapshot.** A test run usually exercises the working files.
Use `argus check --base main --worktree --coverage coverage.xml` to include
your edits with the branch or `argus scan --worktree --coverage cover.out`
for the whole project. Without `--worktree`, `--base main` and `scan` use
committed files by default. Use `--staged` only when the test run matches
what you staged. Argus cannot verify which revision produced a report.

## Which tests reached my edits?

For a Python project using [pytest-cov](https://pytest-cov.readthedocs.io/en/latest/contexts.html),
replace `my_package` with your package and run these commands from the
repository root. Choose a new filename for the [coverage.py export](https://coverage.readthedocs.io/en/latest/commands/cmd_json.html).

```sh
pytest --cov=my_package --cov-context=test --cov-report=
coverage json --show-contexts -o coverage.json
argus check --tests --coverage coverage.json
```

Suppose both a pricing test and a checkout test ran the edited calculation.
The checkout test loads the module dynamically, so it has no import path
to the file. Both can still appear under **Tests that reached edits**.

```text
Tests that reached edits (2)
  tests/test_checkout.py  ·  1 file
    prices.py:12  ·  2 lines
  tests/test_price.py  ·  1 file
    prices.py:12  ·  4 lines
```

`prices.py:12` is the first recorded hit in scope. The counts can overlap.
Argus groups hits by tracked test file and orders tests by how many
source files they reached, then by path. Hits during fixture setup and
teardown count only toward the suite total. Keep the raw JSON private. Pytest IDs can
include parameter values. Argus drops those IDs from its output.

### Other test runners

If you generated a report by running **one test file in isolation**,
give Argus that test's repository path and the report it produced.

```sh
argus check --test-coverage tests/cart.test.js=cart.info --html edits.html
```

Use a tracked test recognized by the code map. This association relies
on the scope of your run and includes any initialization it measured.
Use `--coverage` for a whole suite or a report with its own contexts.
You can combine several inputs, each with its own flag. A hit from a
different input cannot give this test credit.

### Follow a test back to the code

In the [offline report](offline-report.md#open-an-offline-report), choose
**Recorded tests**. Search by test or source path. Select a test, follow
an edited file, then check **Tests that reached this code** for other
tests to run. **Save checklist** keeps the current selection and its
recorded locations. Static suggestions remain available separately.

Use `argus scan --coverage coverage.json --html suite.html` for the
whole commit. The [console scan](repository-scan.md#use-local-test-results)
can also show these links using a local Argus JSON export.

## Read the results

Looking for a starting point across the repository? Run
`argus scan --tests --coverage coverage.xml` to prioritize recorded misses.
You can also [open a local scan in the console](repository-scan.md#use-local-test-results).
The console checks the commit and reads the file in your browser.

Choose **Files with misses** in the offline report. Follow a test link,
inspect the assertions and rerun the suite after changing the test.
**Without data** helps you investigate gaps in the input.

| What you see | What it means |
| --- | --- |
| Hit | At least one supplied run recorded execution at that location. |
| Missed | Every supplied measurement for that location was zero. |
| Without data | No matching path or counter, or a location past the end of the file. Check the selected revision, test scope and paths. |
| Go block | A range of code, shown as `line.column–line.column` with an exclusive end. A block can touch more than one changed line. |

For example, if six lines changed and a report has counters on only two,
Argus counts those two. A continuation line, comment or blank line can lack
its own counter. Block counts stay separate from line counts, even when both
reports cover the same file. The CLI makes no claims about branch coverage.

## Report formats

| Input | Measurements used |
| --- | --- |
| [LCOV](https://man.archlinux.org/man/extra/lcov/geninfo.1.en) | File sections with `DA` line counts and `end_of_record`. |
| [coverage.py JSON](https://coverage.readthedocs.io/en/latest/commands/cmd_json.html) | Executed and missing statements at file level. Optional pytest-cov contexts associate `run` hits with test files. Nested function and class totals are ignored. |
| Cobertura XML from [coverage.py](https://coverage.readthedocs.io/en/latest/commands/cmd_xml.html) or [Coverlet](https://learn.microsoft.com/en-us/dotnet/core/testing/unit-testing-code-coverage) | Class-level line numbers and hit counts. Method entries and branch percentages are ignored. |
| [Go cover profile](https://go.dev/doc/build-cover) | Blocks containing statements in `set`, `count` or `atomic` mode. For a trusted project, generate a profile with `go test -coverprofile=cover.out ./...`. |

Use `--coverage` once per file. Supplying a report twice cannot double
the counts. A line matches by full path and line number. A Go block matches
by full path and both positions.

## When paths do not match

Prefer filenames relative to the repository root. Absolute paths must be
inside the local checkout. Argus also recognizes module-qualified Go paths
and Cobertura source directories. A package name can disambiguate a bare
Go filename. Argus skips ambiguous matches and counts unmatched source
entries without displaying the original filenames. Regenerate reports
with repository-relative paths if they contain a different CI workspace.

An out-of-range line discards the measurements for that file. Conflicting
LCOV checksums or statement counts at the same selected position stop the
import. A valid report can still be stale. Generate fresh reports together.

## Data and limits

Argus reads only the regular report files you name. It uses paths inside
them for matching and never opens those paths. It uploads nothing. Keep
exports private because they include project paths, Git IDs and test results.

- Supply up to 12 files, 32 MiB each and 64 MiB combined, with at most
  500,000 measurements, 500,000 context labels and 500,000 distinct
  test-to-location matches. Cobertura supports up to 100 source roots and
  500,000 class path checks per input.
- JSON and HTML keep up to 256 location ranges per file and 20,000 overall.
  Counts include the remaining locations. `truncated` marks a sampled file.
- `coverage.files[].state` is `measured`, `missing`, `no_overlap` or `out_of_range`.
  Regions with columns are Go blocks. Other regions group adjacent lines
  with the same result. `hit` is a boolean.
- `coverage.files[].tests[]` lists test files with recorded hits. `test`
  is a zero-based index into `coverage.testPaths`. `first` is the one-based
  line of the first hit or the start of its Go block. `lines` and `blocks`
  are distinct counts for that test file. `testReports` counts inputs
  with contexts or an explicit test assignment, even when no hits match.
- Misses and missing measurements are advisory. Neither affects
  `--fail-on-gaps` or the GitHub merge check. An unreadable or invalid
  input exits with code 2.
