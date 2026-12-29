# Argus review design and evaluation

Public documentation reviewed on 2026-12-29. The observations describe published product behavior. Internal designs and relative accuracy remain unverified. The Argus proposals below are design targets.

## What the products document

| Question | Public evidence | Implication for Argus |
| --- | --- | --- |
| What should a later push revisit? | CodeRabbit offers [incremental and full PR reviews](https://docs.coderabbit.ai/guides/commands). Its [review lifecycle](https://docs.coderabbit.ai/guides/code-review-overview) distinguishes outdated lines, closed conversations and verified fixes. | Store the last completed review separately from the latest delivery. Recheck unresolved findings even when the anchor moved. |
| How current is repository knowledge? | CodeRabbit distinguishes [mapped areas and current verification](https://docs.coderabbit.ai/security/attack-surface). Its [delta scans](https://docs.coderabbit.ai/security/delta-scans) revisit changed files and stale or unverified points. Its [PR impact graph](https://docs.coderabbit.ai/security/blast-radius) connects changed code to dependencies, consumers and tests at a specific revision. | Label the graph with its baseline, edge evidence and omissions. Reusing a parsed file says nothing about whether anyone verified its behavior. |
| Which evidence deserves a comment? | CodeRabbit [attributes tool results to rules](https://docs.coderabbit.ai/guides/code-review-overview). Qodo describes [parallel review followed by a judge](https://docs.qodo.ai/code-review) that consolidates duplicates and filters low-confidence issues. | Require a changed-line anchor, affected behavior, evidence and a bounded fix. Count raw signals, confirmed findings and published comments separately. |
| What should become durable context? | CodeRabbit [scopes learnings, offers approval and recommends periodic pruning](https://docs.coderabbit.ai/knowledge-base/learnings). Qodo [links a disputed finding to its originating rule or repository relationship](https://docs.qodo.ai/code-review/chat-with-qodo-in-your-pull-requests). | Show the source, scope and verification date on each memory. Separate dismissing this finding from revising the guidance behind it. |
| Who controls effort and context? | GitHub [supports draft and push triggers, review effort and severity filtering](https://docs.github.com/en/copilot/how-tos/copilot-on-github/set-up-copilot/configure-code-review). GitLab [combines group and project instructions](https://docs.gitlab.com/user/duo_agent_platform/customize/review_instructions/) and [reads exclusion rules from the default branch](https://docs.gitlab.com/user/duo_agent_platform/flows/foundational_flows/code_review/). | Display the effective settings and their origin. Require explicit sharing for organization guidance and prevent PR content from disabling review policy. |

## Proposed priorities

1. **Prove which change was reviewed.** Key state by installation, repository and PR. Record base and head SHAs, settings revision, completion state and scope. Check the live PR before publishing. Superseded, partial and failed runs cannot certify a clean change or advance a completed checkpoint.
2. **Separate three kinds of work.** Index the trusted tree, add a disposable overlay for the proposed changes, then review the diff with a bounded selection of connected paths. Reconcile the entire tree manifest across missed events, reusing unchanged parse results. Include former callers when a definition disappears. If history diverges or policy changes, recompute the relevant scope. Offer a full PR review and an index rebuild as separate actions.
3. **Give evidence a lifetime.** Pin project guidance to trusted file identities. Invalidate on change, deletion or missing proof before reuse. A matching file hash establishes byte identity only. Require periodic human reconfirmation for semantic assumptions and organization policies. A closed thread, a successful parse or repeated use cannot renew that trust.
4. **Explain what was skipped.** Show changed files, selected context, omitted paths, truncation, cancellations, time and cost alongside findings. Link each claim to the reviewed revision. Keep a stable finding identity through line shifts, while allowing a previously fixed issue to surface again.

## Test sequences

Use synthetic repositories with known expected behavior. Replay each sequence from an empty state, then repeat with a warm cache. Keep the expected answers outside the checkout presented to the reviewer.

| Sequence | Required observation |
| --- | --- |
| Change a shared return convention with two unchanged callers, only one incompatible | Identify the affected caller and connect it to the changed line. A compatible twin should produce no finding. |
| Deliver the same push twice, shift lines, fix the issue, then reintroduce it | One initial comment, no duplicate for the shifted line, independent evidence of the fix, then one new report of recurrence. |
| Skip several merges, remove a dependency, rename a file and change a referenced policy | Incremental and clean rebuilds agree on affected paths. No removed edge or stale guidance reaches the review. |
| Repeat repository names across installations and add a second project in one organization | Only explicitly shared guidance reaches the sibling project. Other tenants receive no graph, memory or review data. |
| Start a slow review, push again, cancel the old job and interrupt the replacement | No stale publication or completed checkpoint. Retrying includes all changes since the last successful review. |

## How to make a defensible comparison

- Pin every Sleipnir role to Astra 6.3 at medium effort. Record the resolved model ID, fixture revision, scoring rules, harness build, sandbox image, budget and timeout. Rotate A/B/C order across matched cases. To measure context, hold depth and team size constant. Compare the diff alone, the diff with a graph and the diff with a graph plus validated memories. A depth sweep answers a different question.
- Use separate development and held-out fixture families. Keep repaired twins together. Match each expected issue at most once. Track location accuracy, duplicate comments, false alarms per clean PR, precision and recall by category. Blindly adjudicate unmatched claims before revising any labels, then rescore every arm against the same set. GitHub’s [ReviewBench methodology](https://github.com/review-bench/ReviewBench/blob/main/docs/METHODOLOGY.md) explains the distinction between fixed-label and augmented scoring.
- Report attempted, completed, partial and failed reviews. Pair quality comparisons on the same completed cases and separately show the fraction of planned positive cases successfully detected. A timeout earns no clean-review credit. Mark unavailable spend as unknown. Compare median and p95 latency, total spend per confirmed issue and cold versus warm index work.
- Choose the primary metric and acceptable noise, cost and completion limits before opening the holdout. Report paired differences with uncertainty by resampling whole fixture families. Publish raw denominators when samples are small. A synthetic win supports a conclusion about those fixtures only. Ranking against another product would require comparable runs, permissions, settings and independent adjudication.
