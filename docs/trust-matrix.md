# Who can start a review?

Use **Run review → Preview revision** to see how Argus classifies the current
pull request. A preview shows the head, base, target branch, visibility,
draft state and review restrictions. It starts no work. Confirm the specific
revision and check what Argus can publish before selecting **Start review**.
GitHub enforces merge rules separately.

## Admission matrix

The project must be enabled and its worker ready. Automatic reviews and
trusted commands share the [daily start limit](review-trust.md#daily-review-starts).
Manual console approvals are outside this limit.

The automatic column assumes **Signed webhooks** or **Check GitHub
automatically** is enabled. [Outbound checks](outbound-reviews.md)
also require a private, non-fork repository on a file-only worker, a
complete snapshot and a new eligible revision after the initial baseline.
The command column requires **Allow @argus review commands** and signed
delivery of a new command by a GitHub user with `OWNER`, `MEMBER` or
`COLLABORATOR` association. A bot's own comment is ignored. The same three
associations qualify a PR author with a valid GitHub `User` account for
ordinary review when both branches belong to the same private repository.

| Current PR | Automatic PR review | Trusted command | Manual on Docker | Manual on file-only |
| --- | --- | --- | --- | --- |
| Private, qualifying author, ready | Ordinary | Ordinary | Ordinary | Ordinary |
| Private, qualifying author, draft | Ignored | Ordinary | Ordinary | Ordinary |
| Public repository | Ignored | Ignored | Blocked | Restricted |
| Private, bot author, including drafts | Ignored | Skipped | Blocked | Restricted |
| Private, fork contribution | Ignored | Skipped | Blocked | Restricted |
| Private, outside contributor | Ignored | Skipped | Blocked | Restricted |

**Ordinary** and **restricted** both require confirmation when started
manually. A blocked preview reports `allowed=false` and provides no permit.
A [restricted review](review-trust.md#restricted-reviews) gives the worker
bounded evidence in an empty workspace and excludes project and organization
memories. The selected provider still receives changed text. Findings stay
in Argus by default. An operator can enable [GitHub reports](review-trust.md#github-reports-for-restricted-reviews)
for future manual approvals or approve a single saved report. Neither path
enables automatic review or changes the merge check.

## What the operator sees

- **Ignored** — the [webhook handler](webhooks.md) can reject an ineligible
  signed event with HTTP 204 before a run exists. A disabled trigger,
  duplicate request or full allowance can produce HTTP 202 with no run.
  **Manual** alone grants no command access. A project can explicitly allow
  commands in any mode.
- **Skipped** — a private command identifies the commenter. The PR author
  and source can require a separate lookup. The [runner](../internal/review/admission.go)
  reads current metadata before checkout. If a request needs restricted
  approval or an automatic request now points to a draft or a different
  head, **Reviews** shows a skipped run with a prompt to preview again.
  This can also happen after a private project becomes public. A metadata
  refusal after dispatch uses a start. A request skipped before dispatch
  because the operator lowered the limit uses none.
- **Canceled** — a signed conversion to draft stops work already in flight.
  A later trusted command on a qualifying draft is a separate request.

The [console](../internal/console/approval.go) accepts a single-use permit
for the selected project and PR within five minutes. Submission can succeed
before the runner observes a changed head, base, target branch or restriction
level. In that case the runner skips the review. Check the displayed revision
and preview again. A used permit returns HTTP 409.

## Two bot PRs with the same commits

Supply verification is optional when requesting a review. To record it,
use each PR's own completed report and [operator checklist](verification-checklist.md).
Even when both reports cite the same lockfile and registry configuration,
the second PR cannot use the first PR's permit or evidence run ID. A new
commit also requires a fresh review. Mismatched submissions return HTTP
409 and create no run. Submit the checks only after independently verifying
the exact revision. The follow-up run records the matching report ID and
operator answers. These answers do not change the restricted classification.

## Reproduce the contract checks

```sh
go test -buildvcs=false -race -count=1 -run '^TestTrustMatrix' ./internal/console
```

The [matrix tests](../internal/console/trust_matrix_test.go) use the existing
[loopback GitHub fixture](../internal/console/github_integration_test.go).
They exercise authenticated previews, signed deliveries, the queue and the
operator's run history. Successful dispatch and checklist cases use the
fixture worker. Refusal cases run the production metadata checks. The
first-party draft command exception is defined in the runner's admission
rules. These tests do not perform a checkout, start a model, verify an
upstream artifact, exercise the production sandbox or publish to GitHub.
