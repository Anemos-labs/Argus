# Back up and recover a guarded Argus deployment

This guide covers one Linux file-only deployment with the [guarded launcher](isolation.md#linux-namespace-filtering). Use the original service account and `ARGUS_HOME`. Keep the admin console on its private SSH tunnel. Argus has no built-in state backup, schema downgrade or point-in-time recovery command. Use approved encrypted backup storage with a trusted integrity record.

| Situation | First action |
| --- | --- |
| GitHub is unreachable but the local console works | [Pause affected projects](#when-github-is-unavailable). Preserve the current state. |
| The upgrade failed and the installer verified the previous release | Confirm the revision, projects and retained records in the console. Leave intact data in place. |
| Startup or state loading fails after an incompatible write | Pause deliveries and [restore a compatible recovery point](#restore-after-a-failed-migration). |
| An upgrade marker remains or ownership is unclear | Follow [interrupted upgrade recovery](guarded-upgrades.md#interrupted-or-ambiguous-upgrades). Resolve ownership before stopping or replacing anything. |

## Take a consistent backup

1. Record the source revision, three image IDs, trusted release manifest digest and provider profile in the private operations record. Retain the matching verified release package separately.
2. Pause incoming deliveries at the existing ingress. Stop new manual work and settings changes. Let reviews and map jobs finish or cancel them in the console. Let any evaluation finish or request cancellation through the [batch API](batch-limits.md#administrator-api). Wait for the active and waiting counts to reach zero and for evaluation workers to finish. A canceled history entry can appear before cleanup finishes.
3. In the trusted release directory, run `bash kernel.sh down` for the confirmed service. Keep other writers stopped and record the recovery point in UTC. The catalog, memory and receipts commit separately. A live file-by-file copy can combine different revisions.
4. Use the following allowlist relative to `$ARGUS_HOME/state`. Accept only regular, single-link files in real directories. Preserve exact names, service ownership, directory mode `0700` and file mode `0600`. Verify the encrypted copy against the backup system's authenticated file inventory and digests before resuming work.

| Include | What to preserve |
| --- | --- |
| `catalog.json` | Project registrations, review settings, map summaries, job history and feedback. A missing catalog starts an empty deployment. Require this file for an existing service. |
| `memory/<64 lowercase hex digits>.json` | All permitted project and organization documents, including evidence and renewal counters. Preserve each original filename and scope. |
| `webhooks/receipts.json` | The committed live [delivery receipts](webhooks.md). A missing file starts a new duplicate-suppression window. A corrupt file blocks live startup. |
| Optional `maps/<64 lowercase hex digits>.map` | Reusable per-repository indexes. Omit them if the site requires rebuilding from trusted GitHub data. Search and tracing may be unavailable until then. |
| Optional evaluation aggregates | `bench/console/summary.json`, `bench/console-previous.json`, `bench/summary.json` and existing slots `bench/history/00.json` through `23.json`. These support [history](evaluation-history.md), without resuming a trial. |

**Never archive the service root or the entire state directory.** Console-managed GitHub App secrets live under `state/credentials/` in plaintext. Exclude that directory, the admin token, provider logins and keys, workspaces, sockets, temporary files, logs, pin files, upgrade markers and trial checkpoints. Keep credentials under separate secret management. Never print them or collect environment dumps, headers or raw state responses in a recovery report.

Treat even the allowed files as sensitive. Policies, findings and human-written notes can contain private text. The allowlist cannot detect secrets entered as free text. If a record may contain credentials, withhold it from the archive and follow the site's handling procedure. Mark an incomplete backup as unsuitable for full recovery.

For a planned [guarded upgrade](guarded-upgrades.md), restart and verify the **original** deployment after the cold backup using the commands below. The installer requires a healthy running stack. Keep deliveries paused until the upgrade and checks finish.

## Restore after a failed migration

1. Choose a backup and a trusted release known to read that exact format. The [catalog reader](../internal/console/store.go) rejects unknown fields. Earlier strict readers can reject [renewed memory documents](memory.md#find-notes-that-need-attention). Rolling back image tags leaves all data writes in place. Newer records can include `earlierCode`, `discussionContext`, supporting context counts in `sources` and `sources.files`, `line` on a coverage omission, `checkDecision` or `evidence` on an unconfirmed location. Builds before [the stage timing reader](https://github.com/Anemos-labs/Argus/pull/53) cannot read runs with `stageTimes`. Use a release that understands every saved field or restore its matching pre-upgrade backup.
2. Check the recovery point against removals, revocations, access changes and policy edits since the backup. Do not restore records the organization has required deleted. If you cannot reconcile these changes safely, keep the service paused and escalate to the data owner.
3. With the service stopped, stage a verified copy in a fresh private location outside all service mounts. Keep the failed data isolated under the same retention controls. Promote only the approved paths as a complete set. Avoid merging shards, overwriting newer receipts blindly, editing schema fields or starting a second writer. If newer deliveries exist, reconcile their admission history before reopening ingress.
4. Leave separately managed credentials untouched. On replacement infrastructure, have the authorized operator provision access independently through the [deployment procedure](isolation.md#provision-the-boundary). Without a configured App the console can start but the webhook returns `503`. [Corrupt or unsafe App storage](../internal/appconfig/appconfig.go) can block startup. A backup cannot recreate App access.
5. Restore the verified image IDs and matching launcher as described in [guarded upgrades](guarded-upgrades.md#interrupted-or-ambiguous-upgrades). Use a freshly reviewed absolute `PINS` path. Match the original profile on the check, startup and verification commands. The [managed profile](managed-upgrade.md#fresh-start-or-planned-restart) uses `--managed`, the externally provisioned key profile uses `--heimdallm`, and the default has no profile flag.

```bash
set -euo pipefail
bash kernel.sh check
bash kernel.sh up-fileonly "$PINS"
bash verify-fileonly.sh
```

6. In the authenticated console, confirm the release, expected projects and paused states, policies, history and memory health. Check retained evaluation reports through the [history API](evaluation-history.md#admin-api). A healthy socket alone does not validate memory. The [state view](../internal/console/api.go) loads each registered project's documents on demand. If a check fails, keep ingress paused. Preserve any `.guarded-upgrade` marker until recovery is verified.
7. Reconcile project identity and evidence before resuming reviews. A matching name alone cannot establish the installation and repository IDs. Never transplant a memory shard to another scope. Use **Build code map** on the verified default branch to refresh evidence. Reconfirm claims only after human review.

## When GitHub is unavailable

In **Review settings**, clear **Enable project** and save to pause an affected project and cancel its queued and running jobs. Turning off automatic PR reviews alone still permits eligible commands and map updates. **Remove project** permanently deletes local records and is inappropriate for a temporary outage.

The console can display retained history, settings and memory without contacting GitHub. **Configured** means the App is configured locally. **Recheck runtime** checks worker and provider prerequisites locally. Neither verifies repository access. Live discovery, repository registration, PR previews, fresh maps and publication need GitHub. Keep signature checks, provider restrictions and merge protections in force.

Once access returns, confirm the installed repositories through discovery. Re-enable only authorized projects while ingress remains paused. Check [Run review → Open pull requests](github-inbox.md), refresh affected maps and explicitly rerun unfinished reviews against newly confirmed commits. Restarted jobs become canceled and manual approvals are lost. Check prior GitHub comments and checks before retrying. Resume deliveries after reconciling missed work.

A `202` webhook response can occur for an event targeting a paused project. Redelivery may be suppressed. For receipt storage errors, preserve the running instance when possible and follow the [retry rules](webhooks.md#http-results). Exactly-once execution and automatic replay of missed PRs are unsupported.

## Retention limits

- The [catalog](data-lifecycle.md#retention) keeps up to 200 finished jobs across all projects. Removing a project clears its runs, feedback, map and project notes. Shared organization policies survive until revoked.
- Notes have a human confirmation period of 1–90 days, default 30. Stale and expired entries remain stored but ineligible. Recovery must preserve original dates. Rebuilding a map does not renew a policy.
- Receipts cover up to 8,192 accepted deliveries for 24 hours by default. Evaluation history holds 24 archived or imported summaries in addition to the current and legacy files.
- External backups have their own retention schedule. Apply removal and revocation requirements there too. A restore cannot recover pruned history, recall prior provider requests or reverse GitHub publications.

## Minimum restore drill

Use a private scratch directory with synthetic data only. Exercise the actual backup and restore tooling between two fresh directories. Seed a disabled project, one finished run, a project note, an organization policy and a committed receipt. Put a harmless exclusion marker under a synthetic `state/credentials/`. Require that marker to be absent from the backup and restore. Verify names, digests and permissions before opening the restored copy. Confirm the paused state, history and distinct memory scopes. A repeated synthetic delivery within its receipt window should return `204` without a second admission. On separate disposable copies, confirm rejection of a truncated catalog and a misplaced memory document. Keep the original fixture unchanged.

The [automated recovery drill](../tests/recoveryproof/README.md) exercises these checks with a cold copy and independent restores, using the real offline console and receipt store. It also checks that interrupted jobs stay canceled and that a missing catalog can produce an empty but healthy console. It covers the minimum state set. Run the site-specific exercise separately to verify encrypted storage and actual backup tooling.

```bash
GOPROXY=off go test -buildvcs=false -count=1 -v ./tests/recoveryproof
```
