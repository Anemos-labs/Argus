# Manage ChatGPT and Heimdallm in the Argus UI

Use the managed profile for an authenticated administrator to set up provider credentials in a guarded Linux/amd64 [file-only deployment](isolation.md#file-only-workers). **Enabling this profile permits a fifth HTTPS destination**, `api-staging.heimdallm.com`, even before a key is configured. Approve that destination and the project’s data-sharing policy first. The four original destinations remain `github.com`, `api.github.com`, `api.openai.com` and `auth.openai.com`.

The [managed overlay](../deploy/isolated/managed.yml) adds one private directory to the reviewer. The launcher creates `$ARGUS_HOME/providers` with mode 0700 under the service account and rejects symlinks, incorrect ownership and broader permissions. The reviewer mounts it read-write at `/run/argus-providers` with `ARGUS_MANAGED_PROVIDERS=1`. The Heimdallm key path is `/run/argus-providers/heimdallm.key`. The existing dedicated ChatGPT login path remains `/run/argus-auth/chatgpt.json`. Neither directory is mounted in the broker or bridge. The profile adds no ports or Docker socket.

The deployment checks need no provider credentials. Keep both directories out of backups, release bundles, diagnostic exports and logs. Never put provider credentials in pin files, shell commands, Compose variables or build arguments. Keep the admin token and existing admin access controls in place.

## Upgrade an existing default deployment

1. Pause deliveries and drain jobs. Confirm compatibility with the existing service state and follow the [guarded upgrade procedure](guarded-upgrades.md) to build a verified release. Include `managed.yml` in the transfer.
2. On the trusted operator machine, generate the five-host pin set. Use the private working directory created by the build procedure.

   ```sh
   go run ./deploy/isolated/egress resolve-heimdallm > "$work/pins"
   ```

   Review the public IPv4 addresses and their routing, including the four destinations needed for rollback. Exclude any address routed to the deployment host, LAN or internal services. Transfer the approved pins separately.
3. On the deployment host, complete the [manifest verification](guarded-upgrades.md#verify-and-apply-on-the-docker-host) before executing transferred code. Replace the final installer command with the following one. Use the original service account and `ARGUS_HOME`.

   ```sh
   bash release-install.sh "$RELEASE_SHA256" "$dir.pins" --enable-managed
   ```

   The installer verifies a running four-host default deployment, validates the rollback and target Compose configurations, and tests the candidate worker and five-host kernel policy with synthetic inputs. It then starts the managed profile and verifies the running containers, private sockets and packaged worker. The old release and the new release have separate image IDs in the recovery marker.
4. After successful verification, sign in through the private admin UI. Configure the authorized provider accounts there and review their readiness before enabling jobs. A successful deployment check confirms isolation and local service health. It makes no provider request.

Use `--enable-managed` only for this one-time transition. For **subsequent managed upgrades**, repeat the full release checks and use the following command.

```sh
bash release-install.sh "$RELEASE_SHA256" "$dir.pins" --managed
```

A deployment with a manually provisioned read-only key continues to use `--heimdallm`. The installer refuses a transition from that profile. It never imports the external key. The launcher rejects combined provider flags and managed mode with the sandbox gateway.

## Fresh start or planned restart

For a new installation, complete [file-only preparation](isolation.md#provision-the-boundary) and transfer the trusted images and scripts. Use the five-host resolver above. On a planned restart, drain jobs and run `bash kernel.sh down` for the confirmed Argus project first. From the verified script directory, with `PINS` set to the absolute path of the approved five-host pin file, run the following commands.

```sh
bash kernel.sh check --managed
bash kernel.sh up-fileonly "$PINS" --managed
bash verify-fileonly.sh --managed
```

The launcher requires a new namespace proof on each start. The verifier checks the expected writable directory, file paths, provider flag and five-host broker configuration. It rejects a simultaneous external key mount. It checks directory metadata without opening credential files.

## Recovery

If startup or verification fails during `--enable-managed`, the installer attempts to restore the previous image tags and **default profile**, using only the four original destinations from the reviewed pin snapshot. A failed managed-to-managed upgrade instead restores the previous managed profile and all five destinations. A verified rollback still exits with a failure status. An ambiguous or incomplete recovery leaves `.guarded-upgrade` in place. Follow the [interrupted upgrade procedure](guarded-upgrades.md#interrupted-or-ambiguous-upgrades).

To return to the default profile after a successful transition, first stop scheduling Heimdallm work, drain existing jobs and pause deliveries. Obtain a freshly reviewed four-host pin file using `resolve`. Confirm the release and service account, set `PINS` to that file, and use the verified runtime scripts.

```sh
bash verify-fileonly.sh --managed
bash kernel.sh check
bash kernel.sh down
bash kernel.sh up-fileonly "$PINS"
bash verify-fileonly.sh
```

Run these steps in order and stop on any failure. The default profile removes the additional destination and the providers bind. Profile changes preserve credentials and service data on disk. They do not revoke provider access, undo a state migration or repair incompatible settings. For those cases use the approved credential lifecycle and [data recovery procedure](recovery.md).
