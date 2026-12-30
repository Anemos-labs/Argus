# Designing for a review in progress

The dashboard should answer three questions in order.

1. **What needs my attention?** Lead with the live run or latest outcome. Keep one queue entry per pull request. Link to the exact run. Separate an execution failure from a pending human decision.
2. **Is work advancing?** Show active requests, waiting assignments and returned replies while the model runs. Verification starts after readers finish. Mark a path verified only once every piece qualifies. Keep the map optional, preserve the camera during updates and show the scope of the visible graph.
3. **Can I rely on the result?** Show verified paths, rejected passes, independent votes and usage. Explain missing measurements on older jobs. Keep human checks for dependencies and build changes separate from the approval to run a review. Never infer an attestation from a rerun.

## Reading a report

1. In **Overview**, choose a project in **Review queue**. Pick a category or sort by time. Counts overlap because one PR can have both an unmet rule and a high severity finding. The activity date range below the queue only affects historical metrics.
2. Select a PR. Read the result above the findings and follow the links to the evidence. A failed run with no saved findings leaves the findings count unknown. A passing check covers one revision. GitHub branch rules determine whether that check blocks a merge.
3. For multiple findings, combine search with a severity and, where available, a private rating or GitHub discussion status. **Compare revisions** adds a separate filter for changes since the prior report. **Clear finding filters** resets all of them. A missing finding or a resolved conversation alone cannot establish that the underlying issue is fixed.
4. Use **Next PR** or **Previous PR** to move within that queue. If a PR leaves the queue during a refresh, return to **Review queue** to see the remaining matches. The console keeps these choices in memory for this visit. Selecting a different organization starts a new view.

Try **Explore sample data** and open the first report from the queue. Filter by severity, clear the filter, and follow the unmet rule. The preview uses local examples. It makes no review requests and offers no publication or rating actions.

## Evidence behind the layout

These references describe other products and individual experiences. They suggest tasks to test in Argus. They do not measure success for Argus users.

- [Qodo's PR triage](https://docs.qodo.ai/governance/pr-triage) uses priority and next actions. [GitHub dashboard feedback](https://github.com/orgs/community/discussions/197297) values time filters and flags the cost of dropping familiar context. Argus keeps the repository, PR number, revision and reason together in a compact row.
- [CodeRabbit's status check](https://docs.coderabbit.ai/pr-reviews/status-check) distinguishes whether the reviewer finished from what it found. Argus shows the check conclusion and links to the rule, coverage or findings that need attention.
- [A request to recover older Bugbot issues](https://forum.cursor.com/t/way-to-view-previously-reported-issues/164823) and [a report of premature resolution](https://forum.cursor.com/t/bugbot-appears-to-resolve-prior-inline-findings-after-an-unrelated-commit/154401) point to the risk of losing earlier discussions. Argus keeps old reports available and labels their revision.
- [GitLab appearance preferences](https://docs.gitlab.com/user/profile/preferences/) and [a request for a lighter dashboard](https://forum.cursor.com/t/light-mode-option-for-the-cursor-com-dashboard-page/99815) informed the visible theme menu. Theme and sidebar choices are local to the browser. Queries and project selections stay out of browser storage.

## Product references

[CodeRabbit's review overview](https://docs.coderabbit.ai/guides/code-review-overview) separates its review summary and supporting details and describes incremental reviews. Argus keeps progress visible while the operator explores the evidence. Reusing verified work across revisions would require binding the evidence, dependency context and policy to unchanged inputs. The rolling queue operates within a single revision.

[CodeRabbit walkthroughs](https://docs.coderabbit.ai/pr-reviews/walkthroughs) group changes in one PR comment. Its [discussion commands](https://docs.coderabbit.ai/guides/commands) let a participant close one thread with a reply. [Greptile](https://www.greptile.com/docs/quickstart) also pairs a summary with inline comments and suggested fixes.

Argus puts coverage in one [conversation comment](https://docs.github.com/en/rest/issues/comments) and groups screened findings into a [GitHub review](https://docs.github.com/en/rest/pulls/reviews). A file link in an older report opens code. An [inline review comment](https://docs.github.com/en/rest/pulls/comments) gives that finding a thread where people can [reply or resolve it](https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/commenting-on-a-pull-request). Argus [syncs discussion status](review-trust.md#replying-to-a-finding) without treating resolution as proof of a fix or asking a model to respond.

[GitHub Copilot's review settings](https://docs.github.com/en/copilot/how-tos/copilot-on-github/set-up-copilot/configure-code-review) distinguish automatic review triggers and review effort. Argus keeps project automation separate from reviewer depth and concurrent slots. Restricted public revisions still require explicit approval.

## Repeatable comparison

Use the same head, base, policy, model and depth for each comparison. Record time to first response, peak simultaneous requests, verified paths per minute, incomplete passes, provider turns, output tokens, reported reasoning and cutoff counts. Compare coverage alongside latency. A faster incomplete review cannot establish improved detection quality. Use labelled functional fixtures for that comparison. Retain aggregate counters only.

Read the [GitHub discussion design and acceptance scenarios](review-discussions.md) for the developer workflow after a review.
