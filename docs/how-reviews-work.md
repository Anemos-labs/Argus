# How Argus reviews a pull request

Start with the [first review guide](first-review.md) to run a review. This page explains which evidence reaches the provider, how Argus checks it and when the result can block a merge.

## What does a reviewer see?

Suppose a PR changes a rounding rule in `CalculatePrice`. The change may be one line. To check its effect, Argus can supply the checkout code that calls it, a test for a discounted basket and the documented rounding rule.

| Question | What Argus does |
| --- | --- |
| Just the last commit? | Compares the proposed revision with the [Git merge base](https://git-scm.com/docs/git-merge-base), a common ancestor of the PR and its target branch. This covers the combined changes across commits. Reviewers get the added and removed lines for their assignment. |
| What changes after a push? | When Argus can [compare the two reviews](review-workflow.md#after-another-push), it gives the latest edits priority among similar groups of files. The full PR stays in scope. Every reviewer makes a fresh assessment. |
| What about files outside the diff? | Searches the proposed revision for related source, tests and docs. The service reads Git objects. Each isolated reviewer gets [selected excerpts](briefing.md) with file names and line numbers. |
| Can Argus find a test that never mentions my function? | Yes. It can [follow links](briefing.md#how-argus-finds-tests) from an edit through other files to a test. It reads selected lines. It doesn't run your tests. |
| What if a test disappears? | Argus [checks for lost test links](review-workflow.md#lost-test-links) across the mapped code, even in files the PR didn't edit. It looks for another test path before showing a hint. |
| Do reviewers see related edits together? | Argus tries to put a changed function and its edited caller or test in the same pass. Large edits can still split. [Preview the groups](offline-report.md#see-which-edits-reviewers-read-together) and follow links across passes. |
| Can it find a test without an import? | Yes. Argus can follow [a test that starts a Node.js script](codemap.md#nodejs-script-launches). [Files often edited together](repository-scan.md#find-files-that-change-together) can help Argus find a browser test or caller. It checks the current revision before including an excerpt. |
| How does the reviewer know which test matters? | Argus can show [the path from a test through its callers to the edit](briefing.md#how-argus-finds-tests) when those files are in the same review. It asks the reviewer to check what the test actually asserts. |
| How does Argus know our conventions? | Looks for [project guidance](briefing.md#project-guidance) in the edited directory and its parents. Run [`argus check`](offline-report.md#preview-review-context) to preview likely paths and line ranges locally. |
| Can a reviewer ask for more? | Yes. On eligible parallel Heimdallm passes, one model requests up to four [names or exact lines](briefing.md#additional-lookups) before review. In deep reviews with enough readers, the first group can request up to four more lookups for a second group. |
| Why did a small PR finish quickly? | Several reviewers work at the same time. For a deep review of one small change, four can start together and another four can check their leads. The later readers see edited locations and any extra code Argus found. They reach their own conclusions before the final check. |
| What about older code? | Earlier versions are off by default. To include them on future reviews, enable [Include earlier versions of changed files](briefing.md#earlier-versions) once for the project. This can send deleted code to your provider. |
| How do I check what happened? | Open the context link in the result. [Supporting context](briefing.md#what-did-argus-include) counts the files that supplied extra lines. **Review coverage** shows which changes passed verification on parallel runs. A link on the dependency map alone tells you neither. |

[Public and private PR reviewers work in an empty workspace](#review-access-and-approval), without the checkout or Git credentials. The file-only worker also disables shell access. Approving a public revision starts a review with those limits in place.

### Will Argus remember a developer's explanation?

**[Seen before](finding-history.md#see-earlier-matches)** shows ratings on matching code in this PR. **[File history](finding-history.md#see-earlier-findings-on-a-file)** includes other PRs on that path. Both stay local.

Under **Edit context → [Resolved discussions](briefing.md#resolved-discussions)**, you can limit learning to the current PR or turn it off. By default, reviewers can also see relevant explanations from merged PRs that discussed the same line. If lines were added or removed above it, Argus can follow a unique, unchanged line in the same file. A previous explanation gives the reviewer a claim to check. It never dismisses a finding on its own. For a convention that should last across private PRs, [write a project note](memory.md).

## Can a fast review still check interactions?

On the file-only Heimdallm worker, reviewers work in parallel.
One might start with the checkout
handler, another with a pricing test. Each checks the whole assignment
and predicts what specific inputs should produce. Argus checks
[references to other files](briefing.md#does-a-citation-mean-the-behavior-works)
against the evidence it sent. A reference can show that a reviewer
connected two lines, even when no bug was found.

For a new feature, reviewers look for a case that breaks a specific
promise in the code, callers, docs or tests. For a regression they
compare what happened before and after the edit. A missing test alone
doesn’t establish a bug. [See what these checks catch and miss](review-results.md).

## Did Argus read the file?

Open **View gaps** on the review. Each gap has a reason.

| What happened | What to do |
| --- | --- |
| Git couldn’t return a file | Retry once to fetch it again. |
| A line was hidden or the file exceeded a limit | [Check the affected lines locally](evidence.md#why-part-of-a-file-can-be-missing). A retry on the same commit usually has the same gap. |
| Too few reviewers returned usable answers | Check the file in the diff. A new review may reach agreement on coverage. |
| The final reviewer named a different file | Argus could read the change. It [asks for the exact path again](evidence.md#when-a-final-answer-fails) when time and budget allow. Check the linked file if the gap remains. |
| A reviewer cited a blank line, a line outside the reviewed edits or a line too long to quote | Argus read the edit. It couldn’t link the claim to a usable line. Check the change at the reviewed commit. Fetching the file again won’t fix the citation. |
| The final check failed | Reviewers returned answers. Argus couldn’t verify the result. It can [retry a broken answer once](evidence.md#when-a-final-answer-fails). |

Argus keeps findings it can verify on other files. A gap alone leaves the merge check neutral.

## Why eight reviewers on a project with 128 slots?

**Concurrent reviewers** sets capacity across files. Argus assigns at most eight independent reviewers to a file at once, shared across models. A one-pass PR using one Heimdallm model on the file-only worker can use **ten provider calls**. One selects supporting code, eight review independently and one checks the answers. Extra passes, verification across several models and retries can add calls. [How to read the counters](harness.md#interpreting-evidence).

## Review access and approval

**Every PR gets an isolated workspace.** Argus reads the approved commits and sends screened changes and selected context to the project’s provider. Reviewers receive no checkout or Git credentials. A private project can still use verified notes on eligible PRs.

**Public repositories, forks, bot authors and unverifiable origins require explicit review of each revision.** An operator confirms the current commits in the authenticated console. This permission expires in five minutes and works once. [Restricted reviews](evidence.md) require the file-only worker. These reviews exclude saved notes and keep findings in Argus by default.

To publish [a PR summary and inline discussions](review-trust.md#github-reports-for-restricted-reviews), open the project, select **Edit GitHub settings** and turn on **Post a summary and inline comments on GitHub**. Deployments without inline discussions offer **Post a summary on GitHub**. Each restricted revision still requires manual approval. For a saved run, choose **Reviews → Preview GitHub report** to approve a single publication without enabling future posts.

Argus updates one summary in **Conversation** and groups new findings in one GitHub review. Open **Files changed** to reply to each screened finding or resolve its discussion. **Sync discussions** refreshes thread status in Argus. Closing a discussion does not verify a fix or change an earlier result.

Argus reviews [dependencies, build files and workflows](supply-chain.md) automatically.
Open **Dependencies and builds** for selected [version changes](dependency-delta.md),
[base images](docker-declarations.md) and [GitHub Actions references](action-declarations.md).
The AI checks how the change affects the project. It cannot verify an external publisher.

## Decide what blocks a merge

**Off** sends no check. **Critical and high findings** fails the check on a confirmed critical or high finding. **Any confirmed finding** includes every severity. Unconfirmed concerns are advisory, including for [existing projects](review-trust.md#upgrading-an-existing-project). Select **Also block on unconfirmed concerns** to require action on them at the same severity.

**Missed files and reviewer errors alone do not block merges.** If Argus can verify 11 of 12 files, it posts the results it can confirm and tells you it missed one. Open **View gaps** in Argus for the details. A [neutral check](review-trust.md#reading-the-result) leaves you free to continue even when the review could not start work on any file.

Both enabled thresholds still require passing path rules and [a maintainer reply with a reason](review-trust.md#replying-to-a-finding) on each Argus thread, including outdated discussions. Resolve the threads and run a fresh review.

To enforce the result, configure [GitHub branch protection](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-status-checks-before-merging) to require resolved conversations and **Argus / review** from this App. Restricted revisions need an operator to start the review. Argus never approves, merges or rewrites a PR.

A [path rule](../internal/policy/README.md) can require a separate changed file, such as a change to `tests/**` alongside `service/**`, or flag a change for human attention. A changed test path does not establish that the tests passed. Keep deterministic CI checks in place. A reviewer can miss a problem or misinterpret intent. Treat all proposed fixes as suggestions for human evaluation.

## From queue to publication

1. **Admit approved work.** The queue caps total and per-installation waiting work and schedules installations in turn. The service persists unattended starts before dispatch. [Outbound review records](outbound-reviews.md) and [signed delivery receipts](webhooks.md) survive restarts. Interrupted work is marked canceled in history and can be rerun manually.
2. **Bind evidence to commits.** The service resolves current GitHub identities, fetches with a separate read-only token and verifies the exact commits. The diff uses the merge base. The service reads Git objects without trusting settings, executable hooks or a report in the proposed checkout.
3. **Load context.** The [code map](codemap.md) reuses unchanged Go, Python, Java, [C#](codemap-dotnet.md), Rust and JS/TS records and reads changed objects for the PR overlay. Default-branch pushes refresh the trusted map even if individual PR reviews were skipped. Search the stored map for a path, follow callers and dependencies across several hops, and inspect the [context budget](map-budget.md). Static analysis can miss dynamic dependencies.
4. **Check memory on eligible reviews.** Project notes are pinned to regular files on the default branch. Content, deletion, mode changes or expiry can make a note ineligible. A human can reconfirm or revoke it. Explicit organization policies have a separate lifetime and stay inside the installation and owner. See [memory](memory.md) for limitations. Unchanged bytes cannot establish that a statement still makes sense. Before posting, Argus rechecks the exact set of notes it used, the default branch name and the trusted revision.
5. **Collect independent answers.** Argus uses [Sleipnir](https://github.com/Anemos-labs/Sleipnir) to coordinate reviewers. The default is eight workers plus a coordinator using Astra 6.3 at medium effort. At standard depth an Astra project can opt into eight independent sessions followed by a coordinator. A project can also opt into up to eight distinct Heimdallm models. On file-only reviews Argus dispatches Heimdallm workers directly across concurrent passes, then requests a separate check per model and eligible pass. Each model shares the worker count and budget. Review details show spending, usable responses, nominations and supporting models for each finding. The [harness guide](harness.md) describes the credential and cost boundaries.
6. **Verify before publishing.** Argus checks the answers, coverage and changed-line quotes. A finding needs two independent confirmations for survey and standard, three for deep. Parallel Heimdallm reviewers also [check that the same failure was reported](evidence.md) before counting agreement. Argus rechecks the current commits and updates the GitHub walkthrough. New findings appear on the affected lines or, when GitHub rejects an inline position, in the review body. [Compare revisions](finding-history.md) to see which observations recur.

The reviewer looks for functional regressions and failures of explicit protections such as consent, project isolation, access rules and retention. No exploit generation, project execution or automatic repair is part of the review protocol. Sending a review to a provider may disclose source and relevant notes. Choose models and projects according to your data handling requirements.

[Review workflow](review-workflow.md) · [Operating Argus](operations.md) · [Documentation](README.md)
