# Check a change before opening a PR

Use `argus check` to find affected tests, see which callers need attention and
spot files a live review could miss. It works offline. You need Git and a
local checkout of the project you're changing. There is no setup in GitHub.

## Install once

From a trusted Argus checkout, use the Go version in [go.mod](../go.mod).
Run `go install ./cmd/argus`. Add the [Go install directory](https://go.dev/doc/tutorial/compile-install)
to your PATH if necessary. Run `argus --help` to confirm the installation.

## Choose what to check

Run one command from anywhere in the project worktree.

| I want to check | Command | Comparison |
| --- | --- | --- |
| What I'm editing | `argus check` | HEAD to the tracked working files, including staged changes |
| What I'm about to commit | `argus check --staged` | HEAD to the Git index |
| Only edits since staging | `argus check --unstaged` | Index to the tracked working files |
| What I would open a PR for | `argus check --base origin/main` | Local merge base to HEAD, excluding uncommitted edits |
| Existing maintenance work | `argus scan` | The whole committed HEAD tree |

New files appear after `git add`. A file marked with `git add -N` appears
in the working changes and stays outside the staged comparison. Files
outside Git stay out of scope. A local branch or commit works in place of
`origin/main`. Argus never fetches a missing or stale reference.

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

## Preview review context

Run `argus check --staged` after staging a change. In this example, one
price edit brought in the checkout caller, a test, a nearby guide and a
pricing document. The numbers after each path are inclusive line ranges
in the selected revision.

```text
Context preview  ·  Parallel passes 1/1  ·  6 searchable files
  Edited code    shop/price.ts:1
  Related code   shop/checkout.ts:1-2
  Test           tests/price.test.ts:1-2
  Guidance       shop/AGENTS.md:1-2
  Documentation  docs/pricing.md:1-2
```

Check the listed ranges if a requirement seems easy to miss. Keep
[project guidance](briefing.md#project-guidance) near the code it describes
and use the names of affected functions in relevant docs. A newly edited
guide goes into the change itself.

The preview samples the first three parallel passes with the local map and
the automatic selector. It shows candidates before a provider can ask for
more context. A live review can have different pass boundaries, project
exclusions, map hints or space reserved for history and discussions.
Missing optional context leaves the review gap exit code unchanged.

## Read the report

- **Review gaps** point to binary files, unsupported types, size limits
  and changes withheld by the review filter. If you see a line number, inspect
  that line locally before sharing anything. An incomplete inventory stops
  a live review before model work. Some invalid paths cannot be displayed.
- **Review estimate** uses the [PR pass planner](evidence.md).
  Parallel passes account for the file list in the model response budget.
  The standard count uses the shared change size limit. Project exclusions,
  approval limits, regrouping, provider availability and budget can change
  the actual run. The preview cannot approve a merge or record human verification.
- **What to check** includes earlier relative JavaScript and TypeScript imports
  whose target was deleted and no longer resolves, changed import groups,
  exact copies of at least 256 bytes, removed tests and changes to test reach.
  A surviving subset of an old cycle or copy group stays out of this list.
  Review dynamic loading, aliases and moves manually.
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
standard error. The text view limits long sections to eight entries.
JSON includes all results within the [analysis limits](briefing.md).
Treat reports as project data. They include paths and Git IDs.

| Field | Meaning |
| --- | --- |
| `version`, `scope` | Contract version 1 and the selected comparison |
| `head`, `mergeBase` | Real commit IDs when available |
| `beforeTree`, `afterTree` | Compared tree IDs. Temporary trees can disappear when the command exits. |
| `review` | Inventory, pass estimates, up to 100 named omissions and any supply checks. Absent for a scan or empty comparison. |
| `review.context` | Optional search count, limits and sampled passes. Each `excerpts` entry contains a kind, path and line range. Source text stays out of the report. |
| `changes`, `tests`, `callers`, `checks` | Paths, routes and local observations. A route marked `previous` comes from the earlier tree. |
| `map`, `files` | Map coverage and limits. A full scan includes eligible files. Each `callers` index in a file points to a zero-based position in that list. |

The default exit code is 0 for a report. With `check --fail-on-gaps`, code 1
means an incomplete inventory, binary or withheld work, or filtered working
paths. Suggestions and human verification reminders remain advisory here.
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
rules, revision authorization, provider findings, human requirements and
GitHub discussions separately.
