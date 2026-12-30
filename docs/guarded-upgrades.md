# Upgrade a guarded file-only deployment

Use this procedure for a healthy [file-only deployment](isolation.md#file-only-workers) started by `kernel.sh up-fileonly` on Linux/amd64. The installer expects one `argus-guarded` project, the same service account and data directory, and a compatible state format. It verifies the existing provider profile and preserves it by default. The only supported profile change is an [explicit upgrade from the default to UI-managed credentials](managed-upgrade.md). The installer refuses new installs, stopped stacks and the sandbox gateway profile.

Schedule a maintenance window. Drain reviews, pause incoming deliveries and keep other operators from running launchers or changing image tags until verification finishes. Take a [private backup](recovery.md) using the site's normal procedure. **Rollback restores images and the previous runtime profile.** It preserves any changes made to persistent service data. Handle schema changes and incompatible deployment layouts separately.

## Build on the trusted workstation

Use a reviewed checkout, Linux/amd64 Docker Engine with BuildKit, Bash, GNU coreutils and Go. The builder needs Dockerfile 1.4 or newer for [linked copies](https://docs.docker.com/reference/dockerfile/#copy---link). Set `VERSION` to a unique lowercase release identifier such as the source revision. The builder rejects existing release tags. Record the exact source revision and resulting image IDs. An independent rebuild can differ if upstream package repositories have changed.

```bash
set -euo pipefail
work=$(mktemp -d)
bundle="$work/release"
deploy/isolated/release-build.sh "$VERSION" "$bundle"
```

Repeat builds can reuse compiled Go packages and the read-only files
bundled with the service. Keep the [build cache](https://docs.docker.com/build/cache/optimize/)
on a trusted builder. An empty cache works too. Only the gateway profile
builds the sandbox client. Every release still embeds its own version.

The [builder](../deploy/isolated/release-build.sh) creates the egress broker, one-shot policy helper and file-only reviewer. It saves only their release tags to `images.tar`. The manifest covers that archive, `images.txt`, the installer, the runtime scripts and the five Compose files. Record the printed SHA-256 digest of `SHA256SUMS` in an authenticated release record. The host needs that independently trusted value before it executes any transferred code.

Generate a fresh set of pins on the trusted operator machine. For the [external Heimdallm key](isolation.md#optional-heimdallm-team), managed credentials or a transition to managed credentials, replace `resolve` with `resolve-heimdallm`.

```bash
go run ./deploy/isolated/egress resolve > "$work/pins"
```

Inspect the public IPv4 addresses and confirm their ownership and routing. Exclude internal networks, the deployment host and public addresses routed to local services. The installer requires an explicit reviewed file each time. It never retrieves pins from the running service or refreshes DNS on the deployment host.

## Transfer the release

Set `SSH_HOST` to the service account on the intended host. Verify the SSH host key. Use a new private directory outside `ARGUS_HOME`. The example sends the reviewed pins as a separate sibling file. Keep logins, keys, administrative tokens, workspaces and service state on the host.

```bash
remote=".local/share/argus-upgrades/$VERSION"
ssh "$SSH_HOST" "umask 077 && mkdir -p .local/share/argus-upgrades && mkdir '$remote'"
scp "$bundle"/{SHA256SUMS,images.tar,images.txt,release-install.sh,common.sh,kernel.sh,verify-fileonly.sh} \
    "$bundle"/{live,fileonly,heimdallm,managed,kernel}.yml "$SSH_HOST:$remote/"
scp "$work/pins" "$SSH_HOST:$remote.pins"
```

## Verify and apply on the Docker host

Use the original non-root service account with its local Docker Engine, Compose, Bash, curl, Python 3, GNU coreutils and flock. Set `VERSION` to the same identifier and `RELEASE_SHA256` to the digest from the trusted record. Export the original `ARGUS_HOME` if it differs from `$HOME/.local/share/argus`. Append the appropriate option to the final command.

| Running profile | Requested profile | Installer option | Reviewed destinations |
| --- | --- | --- | --- |
| Default | Default | Omit | Four |
| External read-only key | External read-only key | `--heimdallm` | Five |
| Managed | Managed | `--managed` | Five |
| Default | Managed | [`--enable-managed`](managed-upgrade.md) | Five |

```bash
set -euo pipefail
dir="$HOME/.local/share/argus-upgrades/$VERSION"
cd "$dir"
[[ "$RELEASE_SHA256" =~ ^[0-9a-f]{64}$ ]] || exit 1
printf '%s  SHA256SUMS\n' "$RELEASE_SHA256" | sha256sum --check --strict -
sha256sum --check --strict SHA256SUMS
bash release-install.sh "$RELEASE_SHA256" "$dir.pins"
```

The [installer](../deploy/isolated/release-install.sh) repeats the checksum verification and checks the archive's tag list before loading anything. It rejects foreign project labels, unexpected image IDs, a mismatch with the requested starting profile and incomplete or unsafe pins.

1. Verify the existing stack and validate the Compose configuration for each required profile. Load the candidate under separate release tags and check the three IDs and reviewer revision. Run the candidate worker check in a disposable networkless container with no service mounts or credentials.
2. Preserve the previous images under `argus-ROLE:rollback-HEXID` and record both sets of IDs and profiles in `$ARGUS_HOME/.guarded-upgrade`. The marker lives outside the container mounts. Switch the three `:local` tags while the original containers keep running on their previous IDs. Test the candidate kernel helper and broker in fresh networkless namespaces.
3. Recheck the original container IDs. Stop only the matching guarded project and use the reviewed pins to establish a fresh verified egress policy. Recheck the resulting image IDs, [runtime isolation, socket health and worker readiness](isolation.md#verify-a-running-file-only-deployment).
4. If startup or verification fails, restore the previous tags, restart with the reviewed pins for the previous profile when necessary and verify the previous deployment. A failed transition restores the four-host subset. A recovered upgrade still returns a nonzero status. The installer retains release and rollback images and never prunes Docker resources.

After success, retain the verified runtime scripts and reviewed pins for the next manual restart. Confirm the revision in the admin console and review provider readiness before resuming deliveries. The synthetic checks make no model or GitHub request.

**An open tab can still show the previous version.** Finish any edits
and choose **Reload dashboard**. The browser checks for a new page on
reload. Scripts, fonts and styles use versioned addresses, so an old tab
can keep working with cached files or prompt for a reload when a page
needs a file from the prior release. Reloading leaves running reviews alone.

## Interrupted or ambiguous upgrades

A retained `.guarded-upgrade` marker blocks subsequent upgrades. It records the previous and candidate image IDs and the provider selection. Keep it in place until an operator has verified the running release. Avoid concurrent changes while investigating.

- Compare the marker with the trusted release record, local image IDs and project labels. Check that every service belongs to the expected `ARGUS_HOME`. Resolve any unknown container or changed tag before stopping anything.
- If recovery is necessary, use the trusted launcher from a compatible release. Run `bash kernel.sh down` for the confirmed project. Restore each verified previous image by ID to `argus-egress:local`, `argus-kernel:local` and `argus-fileonly:local` using `docker image tag`. Run `bash kernel.sh check`, then `bash kernel.sh up-fileonly "$PINS"` with a newly reviewed absolute pin path. Use the original profile option for both commands. For a failed `--enable-managed` transition this means four destinations and no provider option.
- Run `bash verify-fileonly.sh` with the same provider option. Confirm all three running image IDs match the selected release. Archive the marker privately outside the service directory only after successful verification.

## Check the build and installer

From the source tree, run the offline checks for the builder, installer, profile parser and verifier. They use synthetic artifacts and a fake Docker engine. These tests do not contact Docker, SSH, any provider or a live service.

```sh
python3 -I -S -B deploy/isolated/releasecheck/test_release.py
python3 -I -S -B deploy/isolated/releasecheck/test_profiles.py
```

To check file permissions, run this separate test with BuildKit. It uses
temporary sample files and may pull the pinned base image. It does not
start Argus or connect to a live installation.

```sh
python3 -I -S -B deploy/isolated/releasecheck/test_assets.py
```
