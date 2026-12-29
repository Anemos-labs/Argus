# Webhook delivery and recovery

The webhook receiver verifies GitHub's HMAC over the original request bytes before handling events or consulting receipts. It accepts pull requests, explicitly authorized review comments, and optional default-branch updates. A close or conversion to draft cancels work. A draft synchronization also stops an outdated command review. Delivery IDs and event names come from headers, so the receiver never uses them as proof of identity.

## Which deliveries can request a review

In **Review settings**, select **Signed webhooks** for automatic PR events.
[Outbound polling](outbound-reviews.md) replaces those events for that project.
For trusted comments, explicitly enable **Allow @argus review commands** using
the configured bot name. This switch defaults to off, including on existing
projects without a saved choice. Selecting **Manual** leaves the switch
unchanged. Keep it off for console-only reviews.

Automatic reviews and comment commands require an explicit `private: true` on the signed repository object. If a visibility string is supplied, it must be `private`. Public, internal, unknown and contradictory visibility data cannot start a review. A missing installation ID, repository ID or valid owner/name also prevents admission.

| Event | Additional requirements |
| --- | --- |
| `pull_request` | The action is `opened`, `reopened`, `synchronize` or `ready_for_review`. The PR is ready, with a valid head commit. The PR author is a named `User` with a positive numeric ID and association `OWNER`, `MEMBER` or `COLLABORATOR`. Bot senders, bot authors, missing accounts and deleted-user placeholders are excluded. |
| `issue_comment` | A new comment on a PR contains the configured command, such as `@argus review`. Its author must be a `User` with one of the same three associations. A trusted comment on a public repository still cannot request a review. |

For a pull request, the head and base must each report the same repository ID and case-insensitive owner/name as the signed repository. Both must explicitly report private visibility. Forks, missing head or base repositories, or contradictory identities are ignored before queue admission.

An issue comment alone does not establish the PR author's identity or the origin of the changes. The worker must recheck the live repository and PR before reviewing. A webhook can never provide the approval reserved for a manual action in the authenticated console.

An event filtered out before admission receives `204` and creates no review or new receipt. Signed close and draft events can still cancel work if the head disappears or visibility changes. Signed, non-deletion pushes to the current default branch can still request a map update. Neither route starts a PR review.

## Daily duplicate checks

Signed PR events, polling and commands share the project's
[daily start limit](review-trust.md#daily-review-starts). Within one UTC day,
Argus counts a PR number and head commit once across automatic PR triggers.
Commands use the PR number and signed comment ID. Redelivering the same
comment cannot spend another slot that day. A new command comment can
request another review of the same head.

A queued request holds a slot. A newer head can replace a waiting request
on that PR. Only the request that starts counts. If the limit is full,
Argus can acknowledge a delivery without creating a run. Events skipped
at the limit stay skipped after midnight. For a required check, inspect
**Reviews** and preview the current revision manually.

## Receipts

The receiver keeps at most **8,192 successful deliveries for 24 hours** by default. It discards the earliest expiration first when the window fills. A receipt contains a one-way digest of the verified authenticator and an expiration in UTC. No raw signatures, delivery IDs, request bodies, repository names, webhook secrets, or credentials are stored. Rotating the webhook secret starts a new identity for deliveries signed under the replacement secret.

For one persistent instance, open one store during startup and reuse it across handler replacements.

```go
store, err := webhook.OpenReplayStore(
    filepath.Join(stateDir, "webhooks", "receipts.json"),
    webhook.DefaultReplayWindow,
)
if err != nil {
    return err
}
handler.Replay = store
```

Use a dedicated, durable, service-owned directory. The store creates a missing parent with mode `0700` and writes private files with mode `0600`. It refuses group- or world-writable parent directories, public files, symbolic-link targets, malformed JSON and oversized snapshots. Choose a positive duration to override the window. A shorter duration caps the remaining lifetime of imported receipts. Expired entries leave memory on access and the file on startup or the next successful write. The active JSON file is bounded to 1 MiB.

Store writes are serialized inside one Go process. The receiver writes and syncs a temporary file in the same directory, renames it over the prior snapshot and syncs the directory before acknowledging acceptance. Use a filesystem supporting these operations. Multiple processes must not write the same receipt file. Leaving `Handler.Replay` nil preserves the per-handler in-memory cache, which resets on restart.

## HTTP results

| Status | Meaning and response |
|---|---|
| `202` | Argus acknowledged the delivery and saved a receipt when configured. A pause, disabled trigger, duplicate request or daily limit can leave no new run. |
| `204` | The event was ignored or the authenticated delivery was already accepted. |
| `400`, `401`, `405`, `413` | Check the request, signature, method and 5 MiB body limit before redelivery. |
| `503` with `Retry-After: 30` | Admission was refused, processing was saturated, or receipt storage failed. Check capacity and storage, then redeliver the failed event. |

Refused work never acquires a receipt. Concurrent duplicates wait for the initial admission outcome. If a write fails **after** the callback accepts work, the instance retains the digest in memory and returns `503`. On the next eligible delivery it retries the write before admitting new work. Retrying the same body while that digest is still active repairs the receipt without running the callback again. Preserve the running instance during recovery when possible.

## Limits and recovery

Delivery receipts, queue admission and project start counts are separate.
A crash before the receipt is saved, expiration or eviction can allow a
redelivery through the receiver. Argus still checks the project's daily
record before dispatch. A restart cancels unfinished jobs and preserves
recorded starts. Use an explicit manual rerun for missed work. These
controls apply to one instance.

Startup fails if the receipt file is corrupt, inaccessible or has unsafe permissions. Restore the private filesystem or a known-good receipt snapshot before restarting. Replacing a damaged file with an empty window loses replay history. An abrupt process exit can leave private `.webhook-receipts-*.tmp` files. They contain no more than a receipt snapshot and are never loaded as committed state.

Run the synthetic HTTP, queue, restart and concurrency tests with `go test -race ./internal/webhook ./internal/queue`. To measure receipt persistence on the deployment filesystem, point the test process's temporary directory at a dedicated scratch location on the same filesystem and run `go test ./internal/webhook -run '^$' -bench BenchmarkReplayCommit -benchmem`.
