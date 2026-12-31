# Local reports and exit codes

[Choose a comparison](local-check.md#choose-what-to-check) and run it in the project checkout.
[See local data and limits](local-check.md#local-data-and-limits) before saving a report.

## Use in an editor or script

```sh
argus check --staged --json
argus check --base main --fail-on-gaps
argus scan --json
```

`--json` writes one versioned object to standard output. Errors go to
standard error. The default text view limits long sections to eight entries.
`check --tests=first` shows up to eight suggestions, including unchanged
tests for the same edits when available. `check --tests` shows the complete
candidate test list and routes. `scan --tests`
focuses on the first eight files to check. Use these options separately
from `--html` or `--json`, which include the full suggested order.
Use [`--task`](local-check.md#prepare-a-review-for-your-coding-agent)
on its own for text you can paste into a coding agent. Use `--json` for
automation.
JSON includes all results within the [analysis limits](briefing.md).
Treat reports as project data. They include paths and Git IDs.

For example, send just the first tests and extra places to inspect to your
editor. With [jq](https://jqlang.org/manual/) installed, run this in a
shell that supports single quotes.

```sh
argus check --staged --json | jq '{
  gaps,
  tests: [.testPlan.first[]?.path],
  nearby: [.review.context.passes[]?.suggestions[]? | {path, line}]
}'
```

An empty list means no suggestions for this comparison. Keep the values
as data. A filename can contain spaces and shell punctuation. Check the
exit code of Argus itself when using a pipeline.

## JSON fields

### Compared versions

| Field | Meaning |
| --- | --- |
| `version`, `scope` | Contract version 1 and the selected comparison |
| `gaps`, `filtered` | Whether any review input was incomplete and the optional count of working paths kept at their staged versions because Git filters apply. |
| `coverage` | Optional [imported measurements](test-coverage.md#data-and-limits), with separate counts for recorded lines and Go blocks. |
| `head`, `baseCommit`, `mergeBase` | The selected commit (HEAD for local edits), resolved target commit and common ancestor. The last two appear with `--base`. |
| `workspace` | Included for `check` of all tracked edits and local branch previews or scans. `target` is `staged` or `worktree`. `committed` counts changes since the branch point with `--base`. Only `worktree` includes `unstaged` edits. `split` counts files edited after staging. `restored` counts paths matching the starting version again. Counts can overlap. |
| `workspace.files` | Up to 1,000 paths with their steps, prioritizing files edited after staging and restored files. `omitted` counts further paths. If `unavailable` is true, ignore all staging counts. The review and its gap status are independent. |
| `beforeTree`, `afterTree` | Compared tree IDs. Temporary trees can disappear when the command exits. |

### Review input

| Field | Meaning |
| --- | --- |
| `review` | Inventory, pass estimates, up to 100 named omissions and examples of dependency or build changes. The `requirements` key keeps its existing name for compatibility. Absent for a scan or empty comparison. |
| `review.inventoryComplete` | False if a path, file type or resource limit prevented a full read. Check the pass estimates for the files Argus can still review. A binary file can be fully read and still have no text to review. |
| `review.fileListIncomplete` | True when Argus could not account for every changed path. No passes can start. Absent otherwise. `--fail-on-gaps` still exits 1 for a single skipped file. |
| `review.groups` | Optional parallel plan. Each `passes[].changes` list contains zero-based indices into `changes`. `otherFilesOnly` flags a group that can get excerpts only from files outside the group. When no excerpts are allowed, `noExcerpts` is `screened` or `size`. Each `links` pair gives caller and dependency indices. `across` counts links crossing passes. `limited` flags an incomplete map or link sample. |
| `review.context` | Optional search count, limits and sampled passes. Each `excerpts` entry contains a kind, path and line range. An optional `reason` gives one match (`linked`, `between`, `test_link`, `lost_test`, `together` or `text`). A `testRoute` lists the files from a selected test to one edit. Source text stays out of the report. |
| `review.context.passes[].excerpts[]` | For edits shared across passes, `changedLine` identifies an edited line in this excerpt's file and `relatedTo` names a linked file assigned to this pass. Both fields are optional. |
| `review.context.passes[].suggestions` | Up to 12 optional places to check beyond this pass's sample. Each has a `kind` (`source`, `caller` or `test`), a `path` and a one-based `line`. |
| `review.context.files` | Distinct paths in the sample. `edited` counts changed paths with extra lines, including `linkedEdits` shared across passes. `source`, `tests` and `docs` count other files. Absent if there was no search. |
| `followUp` | For `--plan`, the reviewed commit and findings in plan order. The `current` line appears only for `unchanged` and `shifted`. Other states are `edited`, `line_removed`, `path_removed` and `unknown`. |

### Changes and tests

| Field | Meaning |
| --- | --- |
| `changes` | Edited paths. For mapped files, `consumers` counts direct callers outside tests. `testDistance` counts links to the nearest test. Absent values mean zero or no known link. Deleted paths use the earlier map. |
| `changes[].afterLines` | Up to four starting lines in the resulting file. A removal can point to a surviving line beside the deletion. This sample can be absent. |
| `changes[].testRoute` | One current route from a test to that edit within three links, when available. In plan mode, only selected targets qualify. A test may reach multiple edits. |
| `tests`, `callers`, `checks` | Each test or caller appears once with one route. A route marked `previous` comes from the earlier tree. Checks identify paths that need attention. |
| `testPlan.first` | Ordered subset of current tests. Each entry has a `path` and one of the shortest `routes` to each assigned file. A one-element route marks a targeted test itself. |
| `testPlan.steps` | Optional link labels for each matched target path in `first`. Each label explains one step in order, so a three-file route has two labels. Values are `imports`, `uses`, `embeds` and `launches`. |
| `testPlan.unlinked`, `testPlan.limited` | Reasons include `removed`, `path_filter` (a supported source path excluded from the scan), `outside_map`, `no_link` and `too_far` (with `distance`). The optional limit flag indicates reduced choice between nearest tests. |

### Project scans and history

| Field | Meaning |
| --- | --- |
| `map`, `files` | Map coverage and limits. `map.tentative` counts possible Go links left out of routes when nonzero. A full scan includes eligible files. Each `callers` index in a file points to a zero-based position in that list. |
| `testPriorities`, `files[].recentEdits` | A scan's ranked list of zero-based `files` indices, omitted when empty. An edit count is present for files with at least three edits in the sample. |
| `checks[].members` | For scan loops, every member as a zero-based `files` index. The example route uses `path` and `related`. |
| `checks[].status` | In `scan --base`, `new`, `changed` or `same` for each current group. |
| `comparison.before`, `comparison.earlier` | Branch point map counts and any changed or missing groups. Each group's `current` indices point into `checks`, starting at zero. An absent list means earlier only. |
| `comparison.moves`, `comparison.lost`, `comparison.gained` | Exact move pairs keyed by current path, and current paths that lost or gained a static test route. Empty collections are omitted. |
| `comparison.earlierSteps` | One step per dependency toward a former test. For a lost link, start at the prior name from `moves` or the same path, then follow the steps to the test. |
| `patterns` | Optional counts for recent commits compared, broad commits skipped, frequently edited files and pairs. `shared` counts joint edits. `limited` marks a shortened selection. |

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Argus produced a report. Read `gaps` before treating a change as fully checked. |
| `1` | Only with `check --fail-on-gaps`. The inventory was incomplete, a file was binary, withheld or filtered, or a fix plan line could not be checked. With `--task` this also includes paths excluded from the tasks. |
| `2` | Invalid arguments or a failed command. |

History hints, test suggestions and dependency or build labels stay advisory.
