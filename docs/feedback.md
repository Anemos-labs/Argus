# Finding feedback

Open a pull request under **Reviews**, select **Rate finding**, and save the outcome that best describes that finding. **Edit feedback** lets you change it or choose **Clear feedback**. The latest saved rating is shared by the console administrators. Repeating the same choice leaves its timestamp unchanged.

| Rating | When to use it |
|---|---|
| Helpful | The finding identified something worth addressing. |
| Incorrect | The finding misunderstood the behavior or available evidence. |
| Duplicate | The review repeated a concern that was already covered. |
| Follow-up | Someone needs to investigate before deciding. |

A rating stays with one project, run, reviewed commit and finding. Rating an older run leaves later reviews of the same pull request untouched. The service accepts ratings on completed or partial PR reviews when the finding has a location, title and at least two independent confirmations. Deep reviews require three. Maps, policy checks, canceled jobs and uncorroborated observations have no ratings.

Ratings are private to the Argus console. They do not write to GitHub, change merge checks, edit findings, train a model or create review memory. The only stored fields are the original finding index, selected outcome and UTC update time. There is no comment text, administrator identity or vote history.

Use [**Open discussion**](review-trust.md#replying-to-a-finding) to reply on
GitHub. **Sync discussions** reads reply counts and thread status without
changing the local rating. Marking a finding **Incorrect** has no effect on its
GitHub discussion.

## Return to a finding

Already reviewing another change to the same file? Choose [**File history**](finding-history.md#see-earlier-findings-on-a-file) and filter by **Rated findings** to revisit earlier decisions without opening a separate search.

If a finding comes back on the same PR, choose [**Seen before**](finding-history.md#see-earlier-matches). In **Private rating**, **Incorrect** filters the selected findings themselves. **Earlier · Incorrect** finds those with at least one match previously rated incorrect. **Earlier ratings differ** helps you review conflicting outcomes. None of these filters changes a rating.

1. Choose **Rate finding → Follow-up → Save feedback**. This rating is shared with the other Argus administrators.
2. Choose [**Reviews → Findings → Follow-ups**](finding-history.md#find-a-saved-finding) for a list of individual findings. Older revisions and closed PRs stay available while Argus retains those runs.
3. Search by PR, repository, commit, title or file. Use **Edit feedback** to change or clear a rating when you finish.

Prefer one row per review? **Reviews → Follow-ups** appears when a finding in the selected organization has that rating. It counts matching reviews and shows the highest severity marked finding in each. Opening the review shows only the marked findings. **Clear finding filters** restores the rest. The check always describes the whole revision.

For a read-only example, open **Explore sample data → Reviews → Follow-ups**.

## Interpreting the project totals

The project's **Finding feedback** panel summarizes the retained sample. Each finding in each eligible run counts separately, even if a later run repeats the same issue. The panel shows how many eligible findings received a rating, then breaks those ratings down by outcome.

For example, if administrators rate 10 of 40 eligible findings and mark six helpful, 25% received a rating and 60% of the rated sample was helpful. The other 30 have unknown utility. Administrators choose which findings to rate, so the sample cannot establish precision across all reviews or reveal missed issues. Use [matched benchmark cases](benchmarks.md) to evaluate known misses and false alarms.

Project removal clears its feedback. Pruning old runs also removes their ratings from the totals. The console retains up to 200 finished jobs across all projects and up to 100 finding summaries per review.

## Admin API

Read `GET /api/state` using the authenticated local console. Each project's `feedbackSummary` contains integer counters named `eligible`, `rated`, `helpful`, `incorrect`, `duplicate` and `followUp`. The optional `feedback` array on a run contains entries with `index`, `outcome` and `updatedAt`. Use the zero-based position in the run's original `findings` array when a view filters or reorders the findings.

Send `POST /api/projects/{id}/runs/{run}/feedback` with the console's same-origin session, `X-Argus: 1` and `Content-Type: application/json`. An example request for the first finding on a synthetic commit is shown below.

```json
{
  "head": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "index": 0,
  "outcome": "helpful"
}
```

Use the exact full `head` from the chosen run. The accepted outcomes are `helpful`, `incorrect`, `duplicate`, `follow_up` and `clear`. A successful update returns HTTP 200. A missing project or run returns 404. A head mismatch or an ineligible finding returns 409. Refresh the run before retrying. A failed save leaves the prior vote intact.
