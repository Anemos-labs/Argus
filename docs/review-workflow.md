# Designing for a review in progress

The dashboard should answer three questions in order.

1. **What needs my attention?** Lead with the live run or latest outcome. Keep one queue entry per pull request. Link to the exact run. Separate an execution failure from a pending human decision.
2. **Is work advancing?** Show active requests, waiting assignments and returned replies while the model runs. Verification starts after readers finish. Mark a path verified only once every piece qualifies. Keep the map optional, preserve the camera during updates and show the scope of the visible graph.
3. **Can I rely on the result?** Show verified paths, rejected passes, independent votes and usage. Explain missing measurements on older jobs. Keep human checks for dependencies and build changes separate from the approval to run a review. Never infer an attestation from a rerun.

## Product references

[CodeRabbit's review overview](https://docs.coderabbit.ai/guides/code-review-overview) separates its review summary and supporting details and describes incremental reviews. Argus keeps progress visible while the operator explores the evidence. Reusing verified work across revisions would require binding the evidence, dependency context and policy to unchanged inputs. The rolling queue operates within a single revision.

[CodeRabbit walkthroughs](https://docs.coderabbit.ai/pr-reviews/walkthroughs) group changes in one PR comment. Its [discussion commands](https://docs.coderabbit.ai/guides/commands) let a participant close one thread with a reply. [Greptile](https://www.greptile.com/docs/quickstart) also pairs a summary with inline comments and suggested fixes.

Argus puts coverage in one [conversation comment](https://docs.github.com/en/rest/issues/comments) and groups screened findings into a [GitHub review](https://docs.github.com/en/rest/pulls/reviews). A file link in an older report opens code. An [inline review comment](https://docs.github.com/en/rest/pulls/comments) gives that finding a thread where people can [reply or resolve it](https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/commenting-on-a-pull-request). Argus [syncs discussion status](review-trust.md#replying-to-a-finding) without treating resolution as proof of a fix or asking a model to respond.

[GitHub Copilot's review settings](https://docs.github.com/en/copilot/how-tos/copilot-on-github/set-up-copilot/configure-code-review) distinguish automatic review triggers and review effort. Argus keeps project automation separate from reviewer depth and concurrent slots. Restricted public revisions still require explicit approval.

## Repeatable comparison

Use the same head, base, policy, model and depth for each comparison. Record time to first response, peak simultaneous requests, verified paths per minute, incomplete passes, provider turns, output tokens, reported reasoning and cutoff counts. Compare coverage alongside latency. A faster incomplete review cannot establish improved detection quality. Use labelled functional fixtures for that comparison. Retain aggregate counters only.

Read the [GitHub discussion design and acceptance scenarios](review-discussions.md) for the developer workflow after a review.
