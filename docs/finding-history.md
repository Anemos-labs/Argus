# Comparing PR findings

Argus compares two retained reviews to help a maintainer decide what to check
again. **An earlier finding missing from the latest report can still matter.**
Open the earlier review and inspect the change before closing a concern.
Comparison never marks a finding fixed or resolves a GitHub conversation.

## Find a saved finding

Open **Reviews → Findings**. Try `orders.ts:33 #12`, a PR link or a few
words from the title. Choose a repository, severity or private rating to
narrow the list. On a phone, open **Filters**. The counts follow the filters.

| View | What it includes |
| --- | --- |
| Latest | The newest review of each PR still open or of unknown status. A clean, failed or pending rerun keeps earlier findings out of this view. |
| Open discussions | GitHub conversations still unresolved at the last sync, including earlier reviews and outdated lines. Closed and merged PRs are excluded. |
| Follow-ups | Individual findings marked for [private follow-up](feedback.md#return-to-a-finding), even after a merge. |
| All saved | Each saved occurrence, including repeated findings across reviews. |

Choose the title to jump to the finding, the path to open the reviewed
commit on GitHub, or **Open discussion** to read the thread. To refresh
a status, open the review and select **Sync discussions**. An unsynced
thread has unknown status. If multiple reports link to the same thread,
**Open discussions** uses the most recent successful sync.

Press Ctrl+K or ⌘ K anywhere to search for a title or path. The console
searches the selected organization. Returning directly from a finding
restores your list and filters. Search text stays in this tab and clears
on reload.

Only confirmed findings saved in completed and partial reviews appear
here. Check the [review report](review-workflow.md#reading-a-report) for
coverage, unconfirmed concerns, rules and the actual merge check.

## See earlier findings on a file

Choose **File history** on a confirmed finding to see earlier reports for
the same path in this project, including other PRs. The button appears when
there is at least one eligible earlier finding. Filter by line number, PR or
rated findings. Open a PR number to jump to the saved finding, the line to see
the file at that commit, or **Open discussion** to read a linked thread.

This list uses retained reviews that finished before the selected run began,
including partial reviews. It respects the review's restriction level.
Ratings belong to their original findings. A thread status reflects its
last sync. The history stays local and the same line number can refer to
different code. Use the stricter comparison below to check for matching
source across revisions of one PR.

## Reading the comparison

| Result | Meaning |
| --- | --- |
| Same anchor | Both reports cite the same exact line of source at the same path and line number in the same category. |
| Possible move | The source text, path and category match at a different line number. Confirm the surrounding behavior. |
| Needs recheck | Repeated lines, competing locations or a change at the same location prevent a unique pairing. |
| New in comparison | Only the selected report has this observation. The behavior might predate both reviews. |
| Not reported this run | Only the earlier report has this observation. Verify it against the current code. |

Even the same anchor can refer to different behavior. For example, deleting a
line can leave a finding attached to the next surviving line. A later deletion
can point to that very same line. File renames, category changes and edits to
whitespace can also separate two observations. Argus does no fuzzy matching,
commit ancestry checks or rename detection here. A force push can replace the
code between reviews.

## Selecting the earlier review

Argus starts at the selected run in the newest-first catalog, ignores other
projects and PRs, and skips comparable reruns of the same head. The first
earlier distinct head is the only candidate. A gap stops comparison. Argus
does not search past that gap for a cleaner report.

Both reviews must meet these conditions.

- They are finished and completed with complete finding summaries, no
  unresolved concerns and no reported partial code map. Both have full head
  and base commit IDs, the same target branch and the same base tip.
- The project ID (installation and repository IDs), repository name, PR
  number and restriction level match. [Restricted reviews](review-trust.md#restricted-reviews)
  compare only with restricted reviews.
- Depth, reviewer count, panel, source history and discussion settings, and the
  ordered list of configured models match. Reviewer wording, severity, votes and the number of comments
  published play no part in the pairing.

The catalog keeps at most 200 finished runs across all projects and at most
100 actionable findings per review. Comparisons use this local record even
when only a subset of findings reached GitHub. A complete empty list can be
compared. Clipped lists, missing evidence or legacy records without
completeness metadata cannot. Older runs remain readable.

## Local API

The authenticated console uses `GET /api/runs/{id}/comparison`. The underlying
function is `console.CompareFindings(runs []Run, currentID string) FindingDelta`.
Its indices are zero-based positions in the original saved lists, before any
UI sorting. A possible response follows.

```json
{
  "state": "available",
  "priorRunId": "previous-review",
  "current": [
    {"index": 0, "state": "same_anchor", "priorIndex": 1},
    {"index": 1, "state": "possible_move", "priorIndex": 0},
    {"index": 2, "state": "needs_recheck"},
    {"index": 3, "state": "new"}
  ],
  "priorOnly": [2],
  "recheckPrior": [3]
}
```

`current` covers the selected review. Only unique matches have a
`priorIndex`. `priorOnly` lists earlier indices missing from this report.
`recheckPrior` lists ambiguous earlier indices. A result other than
`available` omits `priorRunId` and leaves all three arrays empty.

| State | Reason |
| --- | --- |
| `no_baseline` | No earlier distinct head remains in the catalog. |
| `incomplete` | Review coverage, completeness or anchor evidence is insufficient. |
| `scope_changed` | Repository name, base tip, branch or restriction level changed. |
| `profile_changed` | The reviewer configuration changed. |
| `unavailable` | The run is ineligible or its metadata or chronology cannot be verified. |

## Private storage

The private catalog stores an optional `summaryComplete` flag and a 128-bit
anchor key per eligible summary. Argus derives the key from SHA-256 with a
version tag, project and PR scope, restriction level, base tip and branch,
category, exact path and verified head line without its terminator. It omits
the line number, head commit and source-order ordinal. Unusable or redacted
coordinates and sensitive source lines disable key retention for that report.
The comparison adds no raw source to the catalog. A digest of a short,
predictable line may still reveal equality. Treat the catalog as private.

The API returns only states, indices and the eligible earlier run ID.
Comparison data stays out of GitHub, provider prompts and project memory.
It does not affect merge checks, duplicate comment suppression or reviewer
ratings. Feedback stays attached to the run and index where it was recorded.
The comparison is computed on demand and has no separate history store.

For offline verification with generated examples, run these commands from
the repository root.

```sh
go test -race ./internal/console ./internal/review -run '^(TestFindingDelta|TestSummary)'
go test ./internal/console -run '^$' -bench '^BenchmarkCompareFindings$' -benchmem
```
