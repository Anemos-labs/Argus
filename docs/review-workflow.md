# Follow a review

1. **Find the PR.** Use [Open PRs](github-inbox.md#find-prs-that-need-a-review) to see what still needs a review across projects. If you know the PR, [find it by link or number](#finding-a-pull-request) and preview the commits before approving.
2. **Check progress.** Open **Overview → Live activity** and select the run. Expand [Stage times](operations.md#why-is-my-review-taking-so-long) to see where the time went. You can close the dashboard and follow the [GitHub check](review-trust.md#when-github-is-waiting) if enabled.
3. **Read the result.** The [report](review-workflow.md#reading-a-report) separates review completion from the GitHub check. A completed review can still block a merge. A failed review with zero findings can leave files unverified. Open the coverage count to inspect any recorded gaps.
4. **Work through the queue.** Filter **Overview → Review queue** by project and category. **Previous PR** and **Next PR** keep those filters. Use **Reviews** for earlier attempts and [Performance](operations.md) for timing, outcomes and reported usage.

## Finding a pull request

In **Overview → Review queue**, paste a GitHub PR link or search by title,
project, commit, target branch, finding or file. Try `#42` for an exact
number across projects or `owner/repo#42` for one PR. Combine terms to
narrow the list. For example, `checkout address.ts` finds reviews that
mention both words.

The queue shows current work. A row can name the unmet rule, show a
confirmed finding or explain why a file went unchecked. Select **High /
critical** to focus on severe findings even if a rule failed too. Press
Enter to open a single match or move to the first of several. Escape
clears the search.

If a PR has left the queue, choose **Search all reviews** below the results.
This keeps your words and searches history across the selected organization.
Titles come from the [latest GitHub lookup](github-inbox.md#current-work-and-history).
Use the PR number if a title changed or is missing.

- **Looking for unreviewed work?** Choose **Reviews → Open PRs → Needs review**. Search the loaded GitHub titles and target branches. Choose **Preview review** to verify the revision. Opening a saved report and returning to **Open PRs** keeps your filters.
- **Have a link?** Open **Search** with Ctrl+K or ⌘ K and paste a GitHub PR link. A matching saved report appears first, with the reviewed commit and result. **Open picker** lets you request another review. Search stays inside the selected organization.
- **Know the number?** Choose **Run review** and enter `42`, `#42`, `owner/repo#42` or the GitHub link. If the link identifies another available project, choose the named project to switch. You can also find an open PR by title, branch or commit. Enter or the arrow keys move you to a result. A partial list still allows direct number entry.
- **Need to change settings?** In Search choose **Actions** or type `>`. Add part of the repository name to narrow the list. Opening a project editor leaves saved settings unchanged.

Pasted links are parsed locally. Opening the picker requests the selected project's open PRs. **Preview revision** asks Argus to verify the commits. Check both commits and the publication notice before you approve **Start review**.

## Deciding whether to run again

On a partial or failed review, expand **Check these commits locally**.
[Copy the command](local-check.md#check-the-commits-from-a-pr) to inspect
the original changes and test links. This runs on your computer without
asking a model or updating GitHub.

**Same commits** means the latest matching report in this dashboard snapshot has the same project, repository, PR, target branch, head and base commits. **Open report** or **View progress** leaves the preview without starting another review. The project settings may have changed. A missing label just means there is no match in the available history.

Queued and running jobs appear separately for the PR. They can still be checking the commits. Another manual request replaces a waiting review of this PR and waits for any running review to finish.

Before starting, check the time limit, provider and GitHub audience. Heimdallm shares one budget across the passes in each review. Requests in flight can exceed it. Astra uses subscription quota for each pass. To run again, approve a new preview. The displayed expiry uses your local clock. Changing the pass limit requires a fresh preview. Closing the dialog or leaving the page clears the selection.

## Reading a report

1. In **Overview**, choose a project in **Review queue**. Pick a category or sort by time. Counts overlap because one PR can have both an unmet rule and a high severity finding. The activity date range below the queue only affects historical metrics.
2. Select a PR. **Finding rule** shows which issues could block the check. Start with the first shortcut under a failed check. For a strict check, open [unconfirmed locations](evidence.md#large-changes) to see how many reviewers agreed. A passing result covers one revision. GitHub branch rules determine whether that check blocks a merge.
3. For multiple findings, combine search with a severity and, where available, a private rating or GitHub discussion status. **Compare findings** adds a separate filter for changes since the prior report. **Clear finding filters** resets all of them. A missing finding or a resolved conversation alone cannot establish that the underlying issue is fixed.
4. Use **Next PR** or **Previous PR** to move within that queue. If a PR leaves the queue during a refresh, return to **Review queue** to see the remaining matches. The console keeps these choices in memory for this visit. Selecting a different organization starts a new view.

**Discussions** includes PRs that needed replies or resolutions when Argus ran the check, even if the latest review posted no comments. **At check** covers the whole PR. **Last sync** covers the threads linked to that report. If every thread is resolved but a reason was missing, check [how to reply](review-trust.md#replying-to-a-finding) before rerunning. A resolved thread alone leaves the queue. The full report remains in Reviews.

Try **Explore sample data → Overview → Discussions**. Open the ledger PR to see a missing reason with zero open threads. The preview uses local examples. It makes no review requests and offers no publication or rating actions.

Open **Dependency map** to follow callers and dependencies. Drag to orbit, scroll to zoom, select the percentage to reset, or use **Expand** for a larger view. **Clusters** groups connected files. The map samples static links and can miss dynamic calls.

**Explore sample data** opens a read-only workspace. Choose Light, Dark or System from the theme menu, inside the navigation drawer on a phone. Only your theme and sidebar choices persist in browser storage.

## After another push

Open **Since the previous review** in the new report. For example, **2 of
12 files changed · 1 file reverted** means two files in the current PR
changed again or joined the PR. One other file now matches the base and
has left the PR. A rename can count as two paths.

- **View changes on GitHub** opens the diff between the two reviewed
  commits. Later pushes won't change the comparison.
- **Copy test command** lets you [find tests for that update](local-check.md#test-the-latest-push).
- **Previous report** opens the earlier review. Use [**Compare findings**](finding-history.md#reading-the-comparison)
  to check which concerns came up again. A file change alone cannot show
  that a bug was fixed.

Argus compares the current PR with its last saved review when that
review covered every file and finished before this one started. Both
commits must be available in the checkout, with the same target branch
and common starting point. The new commit must follow the previous one.
If the comparison is missing, for example after a rebase, the review
continues as usual. If the previous report expires or you delete it,
Argus removes the comparison too.

The comparison reads Git metadata locally. The report lists up to eight
updated paths from the current review. Argus keeps related edits together
and favors updated groups within the same priority. In a group with both
earlier and newer edits, it can point reviewers to the updated files by
number. This adds no older source or past verdicts to their input.

## Lost test links

Suppose a test imports the cart, which imports the price calculation.
The PR removes that test. Argus can flag `price.ts` even though the PR
never touched it.

Expand **Lost test links** in the review result. The file name opens the
proposed code. **Before this PR** shows how a test used to reach it.
Each step opens its earlier version, including a deleted test. **Outside
the diff** means the PR didn't edit that file.

A different test may still cover the behavior. This hint alone never
blocks a merge. GitHub summaries show counts. Argus keeps up to six
short examples in the local report. When there's more to see, use
**Copy scan command** and open the [full comparison](offline-report.md#compare-scans-across-a-branch)
in your browser. Both commits must be in your checkout.

To try it, choose **Explore sample data → What changed after a push? →
Compare the two reviews**.
The latest edit changed the service. The pricing file stayed the same,
but its link from the service test disappeared.

## Plan fixes

When only some findings blocked a check, choose **Show 1 blocking finding**
or the matching count in your report. This clears earlier filters and shows
the confirmed findings that met the saved rule. **Clear finding filters**
brings back the full list.

Open **Findings → Plan fixes**. You can also search or filter the list by
file, severity or discussion. The plan includes only visible findings with
usable locations. Unconfirmed concerns stay separate.

Argus leaves resolved and outdated discussions unchecked, along with findings
you marked incorrect or duplicate. When the report shows an earlier revision
or a closed PR, choose the items you still want to check. Discussion status
can lag behind GitHub. Refresh discussions before planning if replies have
changed. A line can be outdated while the issue is still open.

- **Developer checklist** includes finding titles, locations and links.
- **Coding agent task** asks for independent verification and regression
  tests. It uses source links and any available discussion links. Supply
  the original claim yourself if a discussion is missing.
- **Save plan** downloads a small JSON file for [`argus check --plan`](local-check.md#follow-up-on-review-findings).
  The file contains the repository, PR number, reviewed commit and the
  selected paths, lines and severities. Expand **Open the plan as an offline
  report** to [recheck those locations](offline-report.md#open-an-offline-report)
  in the browser. Choose **Test list** to see
  [which tests to run first](local-tests.md#choose-tests-to-run-first)
  or **Agent task** to [prepare a fresh review of those lines](local-check.md#prepare-a-review-for-your-coding-agent).
  Adjust the plan path to match your download.

Preview the text before copying it. Keep private project details with
authorized readers and tools. Ratings and replies stay out of both formats
and the download. None of these actions posts a comment, changes a rating,
calls a model or resolves a discussion.

## Finding a previous review

Looking for one comment? In [**Reviews → Findings**](finding-history.md#find-a-saved-finding), search for the file and line, or choose **Open discussions** to see conversations still open at the last sync. Select a title to jump to the exact finding.

For a recurring comment, choose [**Seen before**](finding-history.md#see-earlier-matches) to check earlier ratings, code and discussions on that PR. The history also tells you whether this review used discussion context when that information is available. A count cannot tell you which replies a reviewer saw.

In **Reviews**, choose **All history** to include earlier revisions.
Use the [same search terms as the queue](#finding-a-pull-request).
Search text stays in this tab and clears on reload.

Use **Status** for job progress and **Outcome** for the result. A completed job can have a failed check. **Unconfirmed concerns** finds reports with concerns even if the check passed. A dash in the findings column means the count is unavailable or doesn’t apply. On small screens, open **Filters** to change the options. Close the controls and select a filter tag to remove it.

Use **Rate finding → Follow-up** to [return to a finding](feedback.md#return-to-a-finding) after another review or a merge. The rating stays with the original revision. To share an explanation with future reviewers, use a [resolved GitHub discussion](briefing.md#resolved-discussions) and choose its scope under **Edit context**.

## Trying project settings

**Add project** searches across all connected GitHub accounts. Type an owner or repository name to search every page. Open an existing project or select a new repository and check its visibility and default branch. Changing the search or page clears your selection. Each new project starts in Manual mode.

If a repository is missing, [check the GitHub App’s repository access](https://docs.github.com/en/apps/using-github-apps/reviewing-and-modifying-installed-github-apps#modifying-repository-access) and any pending organization approval. Archived or disabled repositories are hidden. Choose **Refresh repositories** after access changes. Your search stays in the dialog.

In **Projects**, filter registered repositories by name, branch, provider or visibility. Combine terms such as `lyra private` with status, review mode and merge rule. On small screens, open **Filters**. Select **Strict mode** to find either threshold with unconfirmed concerns set to block. Returning from the project restores your filters and focuses the repository. Changing organizations clears them.

**Needs attention** highlights setup or delivery problems. **Starts capped** shows projects where automatic or command starts have reached a limit or all remaining slots are reserved. A project can appear in both. **Review** opens the manual picker for the selected project. Manual reviews are outside the daily start limit and can still consume provider quota or incur charges.

Open **Projects**, choose a repository and expand **How this policy works**. A private project offers examples such as a draft, a new PR and a fork. Every public PR needs manual approval. The preview explains the saved policy. GitHub access, author, current commits and available capacity still need verification for a real request.

In **Edit settings**, use the section shortcuts to move between options. **Policy preview** follows your edits. Select **Preview** on narrow screens. No model runs, GitHub writes or settings changes occur while you explore the examples.

| Section | What to try |
| --- | --- |
| Triggers | Compare a new PR with an existing PR on the first automatic scan. Check the shared daily limit for automatic starts and signed commands. |
| Models | Compare depth, workers, time limits and billing. Heimdallm has a per-review budget. Requests already in flight can exceed it. |
| GitHub | Choose whether restricted reviews may post comments. Separately, choose the [merge check threshold](review-trust.md#enforcing-a-check-on-github) and decide whether unconfirmed concerns should also block. |
| Rules | Require a companion file, flag a path for manual review or change the code map and memory settings. |

Under **Rules**, select **Source → tests**, choose **Add rule** and expand **Test these rules on sample paths**. Put `src/cart.ts` under **Added or modified paths**. Select **Test paths** to see the missing requirement. Add `tests/cart.test.ts` on a second line and test again. Moving that test path to **Removed paths** makes the requirement fail again. The console sends only the draft path rules and example names to the local evaluator. It opens no files and saves no examples.

Dots mark edited sections. **Save settings** applies all sections together. Closing the editor with pending edits offers **Keep editing** or **Discard changes**. Examples and sample paths are temporary.

## Evidence behind the layout

The dashboard should answer three questions in order.

1. **What needs my attention?** Lead with the live run or latest outcome. Keep one queue entry per pull request. Link to the exact run. Separate an execution failure from a pending human decision.
2. **Is work advancing?** Show active requests, waiting assignments and returned replies while the model runs. Verification starts after readers finish. Mark a path verified only once every piece qualifies. Keep the map optional, preserve the camera during updates and show the scope of the visible graph.
3. **Can I rely on the result?** Show verified paths, rejected passes, independent votes and usage. Explain missing measurements on older jobs. Show dependency and build changes in the report. Their presence alone never creates a queue task.

These references describe other products and individual experiences. They suggest tasks to test in Argus. They do not measure success for Argus users.

- [GitHub's repository dashboard](https://blog.github.com/changelog/2026-02-24-repository-dashboard-is-now-generally-available/) combines search and filters. [A report about losing list position](https://github.com/orgs/community/discussions/207613) informed the return behavior. The directory keeps the query in memory and restores focus without putting a repository search in browser history.
- [GitLab's import list](https://docs.gitlab.com/user/project/import/github/#filter-repositories-list) supports filtering before choosing repositories. Argus searches all pages locally and renders up to 50 options at once to [limit the work on each keystroke](https://web.dev/articles/dom-size-and-interactivity).
- [A Bugbot user had trouble finding earlier reports](https://forum.cursor.com/t/way-to-view-previously-reported-issues/164823). The history search accepts [GitHub PR references](https://docs.github.com/en/get-started/writing-on-github/working-with-advanced-formatting/autolinked-references-and-urls) and offers a way to reach older matches. The [Department for Education’s filter design notes](https://becoming-a-teacher.design-history.education.gov.uk/find-teacher-training/exploring-selected-filter-tags/) informed removable tags on narrow screens.
- [Qodo's cross-project findings view](https://docs.qodo.ai/governance/view-all-findings-in-organization) and [a request for a dedicated unresolved filter](https://github.com/orgs/community/discussions/176190) informed the individual findings list. GitHub discussion status and private ratings each have their own view.
- [GitHub saved notifications](https://docs.github.com/en/subscriptions-and-notifications/how-tos/viewing-and-triaging-notifications/managing-notifications-from-your-inbox) and [GitLab's To-Do List](https://docs.gitlab.com/user/todos/) support returning to work later. [Feedback about repeated suggestions](https://github.com/orgs/community/discussions/190754) highlights how context can be lost between reviews. Argus keeps **Follow-ups** attached to their original findings so operators can inspect exactly what they marked.
- [A Bugbot user saw only some repositories](https://forum.cursor.com/t/not-all-connected-github-repos-showed-on-bugbot-screen/163823), and [another saw conflicting usage signals](https://forum.cursor.com/t/bugbot-reviews-fail-with-usage-limit-reached-despite-on-demand-enabled-and-0-spent/179718). Argus counts matches against the registered projects in scope, keeps **Add project** separate and explains which starts count toward the daily limit.
- [GitHub Copilot's review API](https://docs.github.com/en/rest/pulls/copilot-code-review) distinguishes active and completed reviews. A [report about repeat Bugbot runs](https://forum.cursor.com/t/bugbot-triggers-multiple-times-despite-once-per-pr-configuration/162801) illustrates how a changed base can surprise someone expecting a single review. Argus shows the exact revision match and the cost of starting again before approval.
- [Qodo's PR triage](https://docs.qodo.ai/governance/pr-triage) uses priority and next actions. [GitHub dashboard feedback](https://github.com/orgs/community/discussions/197297) values time filters and flags the cost of dropping familiar context. Argus keeps the repository, PR number, revision and reason together in a compact row.
- [GitLab’s merge request homepage](https://docs.gitlab.com/user/project/merge_requests/homepage/) groups work by the action needed. [GitHub users asked to distinguish outstanding comments from resolved ones](https://github.com/orgs/community/discussions/191182). Argus shows what the check required alongside the latest status of the linked threads.
- [CodeRabbit groups blockers separately from advice](https://docs.coderabbit.ai/explain/findings). A [study of developer replies](https://arxiv.org/abs/2607.03316) found that false positives and redundant suggestions were common reasons to reject comments. Argus links to the blocking findings and shows agreement counts for unconfirmed concerns without publishing their text.
- [CodeRabbit's status check](https://docs.coderabbit.ai/pr-reviews/status-check) distinguishes whether the reviewer finished from what it found. Argus shows the check conclusion and links to the rule, coverage or findings that need attention.
- [GitHub documents which files Copilot excludes](https://docs.github.com/en/copilot/reference/review-excluded-files). [A reviewer asked why some files were missing](https://github.com/orgs/community/discussions/152385), and [a Bugbot user saw the same files skipped twice](https://forum.cursor.com/t/local-review-bugbot-always-skips-the-same-files-on-a-large-diff/174649). Argus shows [coverage guidance](review-trust.md#reading-the-result) before repeating a review with known gaps.
- [GitHub rule insights](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/managing-rulesets-for-a-repository) and [a SonarQube request to compare past scans](https://community.sonarsource.com/t/new-quality-gate-over-old-scans/26584) informed **Compare merge rules**. Argus separates the check GitHub received from examples using [the same evidence](review-trust.md#reading-the-result).
- [A request to recover older Bugbot issues](https://forum.cursor.com/t/way-to-view-previously-reported-issues/164823) and [a report of premature resolution](https://forum.cursor.com/t/bugbot-appears-to-resolve-prior-inline-findings-after-an-unrelated-commit/154401) point to the risk of losing earlier discussions. Argus keeps old reports available and labels their revision.
- [GitLab appearance preferences](https://docs.gitlab.com/user/profile/preferences/) and [a request for a lighter dashboard](https://forum.cursor.com/t/light-mode-option-for-the-cursor-com-dashboard-page/99815) informed the visible theme menu. Theme and sidebar choices are local to the browser. Queries and project selections stay out of browser storage.
- [CodeRabbit's settings preview](https://docs.coderabbit.ai/configuration/web-app) and [a report of surprising Bugbot triggers](https://forum.cursor.com/t/bugbot-not-automatically-reviewing-prs/172753) informed the saved and draft examples. [GitLab CI Lint](https://docs.gitlab.com/ci/yaml/lint/) shows the value of checking a sample before applying a policy.
- [Shopify's save bar](https://shopify.dev/docs/api/app-bridge-library/apis/save-bar) and [a GitHub report of lost edits](https://github.com/orgs/community/discussions/118994) informed the unsaved indicator and discard confirmation.
- [GitHub CLI](https://cli.github.com/manual/gh_pr_view) accepts PR numbers and URLs. [A VS Code issue](https://github.com/microsoft/vscode/issues/333149) describes the friction of having a link ready and being unable to paste it. [GitHub's response to keyboard navigation feedback](https://github.blog/changelog/2025-07-16-upcoming-deprecation-of-github-command-palette-feature-preview/) and [GitLab's scoped commands](https://docs.gitlab.com/user/search/command_palette/) informed the search shortcuts.

## Product references

[CodeRabbit's review overview](https://docs.coderabbit.ai/guides/code-review-overview) separates its review summary and supporting details and describes incremental reviews. Argus keeps progress visible while the operator explores the evidence. Reusing verified work across revisions would require binding the evidence, dependency context and policy to unchanged inputs. The rolling queue operates within a single revision.

[CodeRabbit walkthroughs](https://docs.coderabbit.ai/pr-reviews/walkthroughs) group changes in one PR comment. Its [discussion commands](https://docs.coderabbit.ai/guides/commands) let a participant close one thread with a reply. [Greptile](https://www.greptile.com/docs/quickstart) also pairs a summary with inline comments and suggested fixes.

Argus puts coverage in one [conversation comment](https://docs.github.com/en/rest/issues/comments) and groups screened findings into a [GitHub review](https://docs.github.com/en/rest/pulls/reviews). A file link in an older report opens code. An [inline review comment](https://docs.github.com/en/rest/pulls/comments) gives that finding a thread where people can [reply or resolve it](https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/commenting-on-a-pull-request). Argus [syncs discussion status](review-trust.md#replying-to-a-finding) without treating resolution as proof of a fix or asking a model to respond.

[GitHub Copilot's review settings](https://docs.github.com/en/copilot/how-tos/copilot-on-github/set-up-copilot/configure-code-review) distinguish automatic review triggers and review effort. Argus keeps project automation separate from reviewer depth and concurrent slots. Restricted public revisions still require explicit approval.

## Repeatable comparison

Use the same head, base, policy, model and depth for each comparison. Record time to first response, peak simultaneous requests, verified paths per minute, incomplete passes, provider turns, output tokens, reported reasoning and cutoff counts. Compare coverage alongside latency. A faster incomplete review cannot establish improved detection quality. Use labelled functional fixtures for that comparison. Retain aggregate counters only.

Read the [GitHub discussion design and acceptance scenarios](review-discussions.md) for the developer workflow after a review.
