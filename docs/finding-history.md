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
| Seen before | Findings in **Latest** that [match earlier reviews](#see-earlier-matches) of the same PR. Appears when there are matches. |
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

## See earlier matches

Already explained why a finding was incorrect? Open **Reviews → Findings →
Seen before** and choose **Earlier · Incorrect** under **Private rating**.
The latest finding can still be **Unrated**. Choose **Seen in 2 earlier
reviews** on a finding to see the matching reports, ratings and links to
any saved discussions. **Earlier ratings differ** means administrators
recorded more than one outcome across those reviews.

For a worked example, open **Explore sample data → Reviews → Findings →
Seen before** and check where the line moved in PR #824.

The history starts at **Matching code in this PR**. Compare each location
on GitHub before deciding whether the earlier answer still applies. Switch
to **Entire file** to see what else came up on that path. For private,
unrestricted reviews with an earlier rating, **Write project memory** can
start a [project note](memory.md) with the current file path. You write
the claim yourself. An active, verified note can reach the review provider.
Ratings stay in Argus.

Each link needs a unique match on the exact source line, file and category.
The code can move between commits. A rerun on the same commit must cite
the same line number. A complete review with no matching finding can sit
between two matches. Overlapping or incomplete reviews, changes to the
[review scope or settings](#selecting-the-earlier-review), or competing
observations at either location break the link.

**Compare findings** shows which findings appeared, repeated or went
missing since the previous comparable commit. **Seen before** can span
more reviews. A missing finding doesn't prove a fix. To see the actual
edits, open [**Since the previous review**](review-workflow.md#after-another-push).

## See earlier findings on a file

Choose **File history** on a confirmed finding (or **Entire file** from an
earlier match) to see earlier reports for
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

In authenticated `GET /api/state` responses, a run with earlier matches
has `earlierFindings`. For example, `[{"runId":"prior","pairs":[[1,3]]}]`
links the second finding to the fourth in run `prior`. Both indices are
zero-based. Each pair points to the most recent match. Follow that run's
links to see older occurrences. Argus builds them from the retained snapshot
without storing another copy of the history or returning the source keys.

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
go test -race ./internal/console ./internal/review -run '^(TestFindingDelta|TestSummary|TestEarlierFindings)'
go test ./internal/console -run '^$' -bench '^Benchmark(CompareFindings|EarlierFindings)$' -benchmem
```
