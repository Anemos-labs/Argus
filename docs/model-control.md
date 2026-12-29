# Pausing model work

Use **Settings → Emergency pause → Pause model work** to stop new PR reviews and live evaluations for every project, organization and provider served by this instance. You can do this while a batch is running. The control applies to both Astra and Heimdallm.

The service cancels queued reviews, requests cancellation of running reviews and the current evaluation, and revokes outstanding manual approvals. A provider request already sent may still finish or incur usage. Check the provider's records for charges. An independent CLI process or another Argus deployment has its own controls.

Code maps, saved reports, project settings and [performance measurements](operations.md) remain available. Signed webhook deliveries can still be acknowledged. A paused review is skipped or canceled and will not start later on its own. A required GitHub check can still be outstanding.

## Stop one review or project

| Scope | Control |
| --- | --- |
| One review | In **Reviews**, open the run and choose **Cancel run**. |
| Automatic PRs and commands for one project | In **Review settings**, choose **Manual**, clear **Allow @argus review commands** and save. Argus cancels jobs from the disabled triggers. Manual approvals remain available. |
| All project jobs, including map updates | Clear **Enable project** and save. The project keeps its settings and history. |

Canceling a waiting automatic or command review frees its reservation.
Canceling after dispatch leaves the
[daily start count](review-trust.md#daily-review-starts) intact.
Lowering the limit can prevent queued reviews from starting. To stop an
active review, use a cancellation control above.

## Confirm a pause

Check the global pause banner and wait for any active evaluation to stop. A saved pause survives service restarts and runtime checks. If the console shows **Pause not saved**, the running process is paused. Check the state volume and use **Retry pause** before restarting the service. A restart with an older catalog can restore the previous behavior.

To resume, read the current scope in Settings, tick the confirmation and choose **Resume model work**. Existing project rules, provider readiness, daily start counts and review permissions still apply. [Outbound checks](outbound-reviews.md) take a fresh baseline without queuing missed PRs. Request a fresh preview for manual reviews. For an unfinished evaluation, check the [batch limit](batch-limits.md) before submitting its configuration again.

Before downgrading, confirm that the older build supports the current catalog fields, including a saved pause. Follow the [guarded upgrade procedure](guarded-upgrades.md) and keep a private backup. Image rollback alone cannot undo a state migration. Keep incoming work disabled during recovery.

## Administrator API

Use the authenticated console origin and session. Send JSON with the standard `X-Argus: 1` header on writes. Keep revision values in memory for the current session.

| Method and path | Request or response |
|---|---|
| `GET /api/state` | `system.modelPause` includes `paused`, `persisted` and the latest `revision`. |
| `POST /api/model/pause` | Send `{}`. Each successful save records a new pause revision. A storage error returns HTTP 503 while the process remains paused. |
| `POST /api/model/resume` | Send `{"revision":"<current revision>"}` after confirming the scope. A stale revision returns HTTP 409. A failed save leaves the pause active. |

Refresh the state after a change or a lost response. A pause in another operator window invalidates an earlier resume confirmation. The revision identifies a particular pause and grants no authority to access the service.
