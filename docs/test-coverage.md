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
locations in committed HEAD. Both commands limit measurements to eligible
[code map](codemap.md#coverage-and-limits) source files and exclude recognized
test files.

**Match the snapshot.** A test run usually exercises the working files.
If you choose `--staged` while you have later unstaged edits, your report
may describe different lines. Likewise, `--base main` and `scan` use
committed files. Argus cannot verify which revision produced a report.

## Read the results

Looking for a starting point across the repository? Run
`argus scan --tests --coverage coverage.xml` to prioritize recorded misses.
You can also [open a local scan in the console](repository-scan.md#use-local-test-results).
The console checks the commit and reads the file in your browser.

Open the [offline report](local-check.md#open-an-offline-report) and choose
**Files with misses**. Follow **Tests to try** to inspect a test, change it
and rerun your suite. The checklist includes the missed locations for the
current filter. **Without data** helps you investigate gaps in the input.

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
  500,000 measurements. Cobertura supports up to 100 source roots and
  500,000 class path checks per input.
- JSON and HTML keep up to 256 location ranges per file and 20,000 overall.
  Counts include the remaining locations. `truncated` marks a sampled file.
- `coverage.files[].state` is `measured`, `missing`, `no_overlap` or `out_of_range`.
  Regions with columns are Go blocks. Other regions group adjacent lines
  with the same result. `hit` is a boolean.
- Misses and missing measurements are advisory. Neither affects
  `--fail-on-gaps` or the GitHub merge check. An unreadable or invalid
  input exits with code 2.
