# Argus documentation

[Try the demo](first-review.md) · [Check a change locally](local-check.md) · [Connect GitHub](github-registration.md) · [Back to Argus](../README.md)

## Work on a change

| I want to… | Where to start |
| --- | --- |
| Pick tests before committing | [Choose a change](local-check.md) and [select tests](local-tests.md) |
| Use Argus in a script | [JSON fields and exit codes](local-output.md) |
| See which edits your test run missed | [Import test coverage](test-coverage.md) |
| Decide where to add tests across a repository | [Test priorities](repository-scan.md#where-to-add-tests-first) or [scan locally](local-tests.md#find-where-to-add-tests) |
| Find files that lost their last link to a test | [Compare scans](repository-scan.md#compare-scans) or [compare a local branch](offline-report.md#compare-scans-across-a-branch) |
| Explore changes without a server | [Offline report and checklist](offline-report.md#open-an-offline-report) |
| Check which files can inform a review | [Preview context locally](offline-report.md#preview-review-context) and [write project guidance](briefing.md#project-guidance) |
| Find who calls a file | [Code map](codemap.md) and [C# projects](codemap-dotnet.md) |
| Review an open PR | [First review](first-review.md#review-a-real-pr) and [PR picker](github-inbox.md) |
| Check why a run is slow | [Live progress](operations.md#why-is-my-review-taking-so-long) and [stage comparisons](operations.md#compare-review-stages) |
| Understand a failed check | [Read the report](review-workflow.md#reading-a-report) and [interpret the result](review-trust.md#reading-the-result) |
| Take findings into your editor | [Plan fixes](review-workflow.md#plan-fixes) and [locate reviewed lines](local-check.md#follow-up-on-review-findings) |
| Respond to a comment | [GitHub discussions](review-discussions.md) and [maintainer replies](review-trust.md#replying-to-a-finding) |
| Find a specific line or open discussion | [Search saved findings](finding-history.md#find-a-saved-finding) |
| Check whether a finding appeared before | [Revision comparison and file history](finding-history.md) |
| Check the cost of a rerun | [Preview the work](github-inbox.md#check-the-work-before-approving) and [compare attempts](operations.md#compare-pr-usage) |

## Set up a team

- [Connect a GitHub organization](github-registration.md), [add a provider](provider-setup.md) and [choose Heimdallm models](model-catalog.md).
- [Try a policy](review-workflow.md#trying-project-settings), [require specific files](../internal/policy/README.md) and [configure merge checks](review-trust.md).
- See [who can start a review](trust-matrix.md). For eligible private projects, choose [outbound polling](outbound-reviews.md) or [signed webhooks](webhooks.md).
- [Rate a finding privately](feedback.md), [reuse explanations from this PR or merged PRs](briefing.md#resolved-discussions) or [keep a project note](memory.md).
- [Understand dependency and build changes](supply-chain.md). See [dependency versions](dependency-delta.md), [container images](docker-declarations.md), and [workflow actions](action-declarations.md).

## Understand an AI review

- [How reviews work](how-reviews-work.md) covers the diff, context selection, reviewer counts, evidence checks and publication.
- [Supporting context](briefing.md) explains related code, optional earlier versions and additional lookups.
- [Restricted evidence](evidence.md), [supporting definitions](evidence-supplement.md) and [worker tools](restricted-tools.md) explain what reviewers can read.
- [Replay public PRs](reviewbench.md) to see which bugs Argus catches with and without repository context.
- [Review measurements](../MEASUREMENTS.md) and [batch limits](batch-limits.md) cover controlled experiments.

## Operate a deployment

- [Install offline or live](isolation.md), choose [file-only workers](file-only.md) or [sandbox workers](sandbox.md), and follow the [managed provider upgrade](managed-upgrade.md) when needed.
- [Configure the Sleipnir sign-in adapter](sleipnir-login-adapter.md) and [check provider readiness](provider-setup.md#what-readiness-means).
- [Monitor performance and usage](operations.md), [pause model work](model-control.md) or [budget the code map](map-budget.md).
- [Handle saved data and removals](data-lifecycle.md), [upgrade a guarded installation](guarded-upgrades.md) and [recover state](recovery.md).
