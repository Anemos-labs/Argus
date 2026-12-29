# Run Argus with an isolated control plane

**The default deployment is offline.** It serves the UI, stores settings and accepts local administration over a private Unix socket. It has no network interface beyond loopback, published ports, Git client, model login, shell or Docker engine access. Live GitHub operations, reviews and model evaluations require the [separate live deployment](#live-review) and its external infrastructure.

| Boundary | Offline | Live review |
| --- | --- | --- |
| Browser | SSH to the admin socket | Same |
| GitHub deliveries | Disabled | Separate webhook socket behind a TLS reverse proxy |
| Reviewer network | Docker `none` | Shares a `none` namespace with the loopback proxy bridge |
| Outbound service access | None | Four pinned HTTPS destinations on a filtered network, with one optional provider |
| Execution | Static Go program | Sleipnir and a restricted sandbox client with a separate isolated worker |
| Credentials | Private admin token and any saved app configuration | Also a dedicated Sleipnir login |

Both deployments run as a non-root UID with all capabilities dropped, a read-only root filesystem, bounded memory, CPU and processes, no new privileges and no Docker engine socket. The host administrator and Docker daemon remain trusted. Keep the service data on a private encrypted filesystem. GitHub App settings can include a private key and webhook secret protected by filesystem permissions. Keep the state, work directories, login, backups and tokens out of source control and build contexts.

## Offline install

Use Linux, Bash, OpenSSH, Docker Engine, curl, GNU coreutils and flock. The build client also needs BuildKit and the Go toolchain specified in [go.mod](../go.mod). Use an ordinary non-root account with Docker access. These examples assume a conventional Docker Engine with direct UID mapping. For a remapped or rootless daemon, provision equivalent UID permissions on the host before deployment. Keep private directories at mode 0700 and secrets at 0600.

Run the following from the repository root on the build client. Set `SSH_HOST` to the intended SSH destination. Verify the host key and use a trusted checkout. Set the build architecture to `arm64` for an ARM64 server.

```sh
release=$(mktemp -d)
deploy/isolated/build.sh "$release/argus.tar" amd64
ssh "$SSH_HOST" 'umask 077 && mkdir -p "$HOME/.local/share/argus-release"'
scp "$release/argus.tar" "$release/argus.tar.sha256" \
  deploy/isolated/common.sh deploy/isolated/prepare.sh \
  deploy/isolated/install.sh deploy/isolated/verify.sh \
  "$SSH_HOST:.local/share/argus-release/"
ssh "$SSH_HOST" 'cd "$HOME/.local/share/argus-release" && bash install.sh argus.tar'
```

The packaging path disables Go module downloads, builds a static Linux executable, sends only the binary and build recipe to Docker, and creates a scratch image. The UI and image label carry the short Git revision with a `-dirty` suffix for uncommitted changes to the Go application. Set `ARGUS_VERSION` to an explicit release identifier when building from a source archive or through Compose. The installer checks the bundled SHA-256 manifest for transfer damage. Authenticity comes from the trusted build and SSH connection. Never load an archive from an untrusted source.

The host service defaults to `argus` with data in `$HOME/.local/share/argus`. For a separate deployment choose a unique `ARGUS_CONTAINER` and short absolute `ARGUS_HOME`. Set them consistently on the host. The installer creates the admin token once. A subsequent install stages the new image, replaces only a matching managed container, checks isolation and socket health, and restores the previous container on failure. Back up state before upgrading. Image rollback keeps the existing data directory and cannot undo a data migration.

### Connect the browser

```sh
deploy/isolated/tunnel.sh "$SSH_HOST" 7381
```

Open [Argus on loopback](http://127.0.0.1:7381/) while the command is running. For a custom remote data location set `ARGUS_REMOTE_SOCKET` to the absolute remote path ending in `/run/admin.sock`. Admin login uses the token in `$ARGUS_HOME/admin.token` on the host. Transfer it privately using a password manager or encrypted channel. Keep it out of URLs, shell history, chat and logs. Closing the tunnel removes the local listener. SSH must permit local forwarding to Unix sockets. No remote HTTP port or LAN firewall opening is required.

The tunnel uses [OpenSSH local forwarding](https://man.openbsd.org/ssh.1#L) to a Unix socket. Binding only to loopback limits reachability to processes on the client PC. Login still matters on shared machines. Never expose the admin socket through the public webhook proxy.

### Verify or use Compose

Run `bash verify.sh` in the host release directory to check the managed container, mounts, limits, user, dropped capabilities, ports, network mode, token permissions and socket health. On a Linux build client, `deploy/isolated/smoke.sh` exercises a disposable install, inspects the process capability mask, seccomp mode and network devices, checks the UI, rejects a damaged archive, and verifies restart and upgrade persistence.

The root [Compose file](../docker-compose.yml) provides the same offline limits when building from source. Run from a trusted checkout on the Docker host. Choose either the installer or Compose for a data directory. Keep a single writer per state directory.

```sh
export ARGUS_UID="$(id -u)" ARGUS_GID="$(id -g)"
deploy/isolated/prepare.sh
docker compose --env-file /dev/null up -d --build
deploy/isolated/verify.sh
```

The source build can fetch its digest-pinned Go image. The offline packaging path above works with the toolchain already present and no registry connection. Docker documents the [none network driver](https://docs.docker.com/engine/network/drivers/none/), [runtime constraints](https://docs.docker.com/engine/containers/run/) and [daemon trust boundary](https://docs.docker.com/engine/security/).

## Live review

Use [live.yml](../deploy/isolated/live.yml) only after the external firewall and sandbox worker are provisioned. The default deployment never enables this path automatically. Stop the offline service before reusing its state or socket directories.

```text
browser ── SSH ── admin.sock ───────────────┐
GitHub ── TLS ingress ── github.sock ───────┤
                                            ▼
                                  Argus and Sleipnir
                                  ├── review.sock ── isolated sandbox gateway
                                  └── loopback proxy bridge
                                               │ Unix socket
                                               ▼
                                         egress broker ── filtered IPv4 HTTPS
```

### Provision the boundary

1. Use `deploy/isolated/prepare-live.sh` on the destination to create private directories. Select an absolute data root and the UID and GID of the dedicated service account.
2. Follow the [sandbox gateway instructions](sandbox.md). The live image installs the restricted RPC program as `/usr/local/bin/docker`. It expects only the gateway socket at `$ARGUS_HOME/engine/review.sock`. Configure the same absolute `$ARGUS_HOME/work` path, service identity and immutable sandbox image digest on both sides. Run the gateway with a dedicated rootless engine in a disposable networkless worker environment with cgroup limits. The engine and work directories must both be owned by the service identity with mode 0700. Never substitute a Docker daemon socket.
3. Provision the dedicated Sleipnir login as `$ARGUS_HOME/auth/chatgpt.json` with mode 0600. The folder must be 0700 and dedicated to this login. Leave `config.json` absent or use an empty JSON object. The reviewer needs directory write access for native refresh locks and atomic token rotation. The sandbox never receives this directory. Use the account authorized for Argus and keep personal Sleipnir state separate.
4. On a trusted operator machine with Go, resolve the four default service names. Inspect the IPv4 destinations before deploying and refresh the pins if their DNS records change.

```sh
PINS=$(mktemp)
go run ./deploy/isolated/egress resolve > "$PINS"
```

5. Provision an **external filtered Docker network** dedicated to the egress broker. Deny access to the gateway host, LAN, internal subnets, metadata services, other containers, IPv6, loopback destinations outside the container and the deployment's own public IPs. Permit only outbound IPv4 TCP 443 to the approved IPs and return traffic. Include host input and forwarded traffic in the policy. Verify the effective firewall separately. A default Docker bridge alone is insufficient. This repository does not change the host firewall.
6. Route only the GitHub webhook endpoint through a TLS reverse proxy to `$ARGUS_HOME/webhook/github.sock`. The ingress must preserve the original request body and GitHub signature headers. It must never receive access to the admin socket, login directory or state.

### Start the live stack

Build on a trusted build machine. The optional [live image](../deploy/isolated/Dockerfile.live) fetches the pinned Sleipnir v1.22.2 module and verifies its content digest. It includes Git, the RPC shim, and the synthetic evaluation corpus. The proxy uses a separate scratch image. Neither image contains account credentials. For a disconnected host, transfer these images through the same trusted release channel using Docker image save and load.

Set `ARGUS_EGRESS_NETWORK` to the pre-provisioned network name and `ARGUS_SANDBOX_IMAGE` to the local digest accepted by the gateway. Keep the approved pin file outside the repository on the target machine. Include the project Compose files there. In this example `PINS` points to the absolute path of that file.

```sh
export ARGUS_UID="$(id -u)" ARGUS_GID="$(id -g)"
export ARGUS_HOME="$HOME/.local/share/argus"
export ARGUS_EGRESS_NETWORK ARGUS_SANDBOX_IMAGE
docker compose -f deploy/isolated/live.yml --env-file "$PINS" config --quiet
docker compose -f deploy/isolated/live.yml --env-file "$PINS" build broker reviewer
docker compose -f deploy/isolated/live.yml --env-file "$PINS" up -d --no-build
docker compose -f deploy/isolated/live.yml --env-file "$PINS" exec -T bridge /argus-egress ready
```

The readiness command confirms the bridge passes a deliberately disallowed request to the broker and receives a denial. It contacts no outside service. It does not prove host firewall configuration, GitHub App installation, provider access, model availability or successful PR review. Check the admin console over SSH, configure the GitHub App and verify delivery and a known review in an authorized test repository before enabling production projects.

### Optional Heimdallm team

The default deployment has no Heimdallm key mount or route. To opt in, provision an authorized service key at `$ARGUS_HOME/heimdallm.key` as a regular file owned by the service UID, mode 0400 or 0600. Keep it outside the ChatGPT login directory. The [explicit overlay](../deploy/isolated/heimdallm.yml) mounts only this file read-only at `/run/secrets/heimdallm`. The container receives the file path in `HEIMDALLM_API_KEY_FILE`. Never pass the key as a Compose variable or build argument.

The additional host is `api-staging.heimdallm.com`, the endpoint in [Sleipnir v1.22.2](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/providers.go#L43-L48) and the [Heimdallm API documentation](https://staging.heimdallm.com/docs). Verify the destination and the project's data-sharing policy before enabling this team. Generate the expanded pins on the trusted machine, update the external firewall and use the same overlay for every subsequent Compose command.

```sh
PINS=$(mktemp)
go run ./deploy/isolated/egress resolve-heimdallm > "$PINS"
docker compose -f deploy/isolated/live.yml -f deploy/isolated/heimdallm.yml --env-file "$PINS" config --quiet
docker compose -f deploy/isolated/live.yml -f deploy/isolated/heimdallm.yml --env-file "$PINS" up -d --no-build
```

The overlay enables a separate broker mode. Merely setting an environment variable on the default broker cannot authorize this destination. Select the intended team in the UI. To revoke access, revert to the base live configuration, remove the additional firewall permission and rotate the service key.

### What the egress policy enforces

The bridge listens only on `127.0.0.1:18080` in the reviewer's networkless namespace. It forwards to a private socket shared only with the broker. By default the broker permits HTTPS CONNECT on port 443 for exactly `github.com`, `api.github.com`, `chatgpt.com` and `auth.openai.com`. The last host permits native login renewal. It checks the TLS server name with Go's [ClientHello parser](https://pkg.go.dev/crypto/tls#ClientHelloInfo) and forwards the original bytes. Clients retain certificate validation. No private CA, decryption or request logging is involved.

The broker dials pinned IPv4 literals, never performs DNS at request time, and rejects [special-use address ranges](https://www.iana.org/assignments/iana-ipv4-special-registry/iana-ipv4-special-registry.xhtml). Invalid pins block startup. An unapproved CONNECT target, a mismatched server name or malformed TLS is denied before any upstream dial. The application cannot use arbitrary ports or hosts. The policy allows traffic to the approved services and cannot inspect encrypted URLs or enforce per-repository access. The separate firewall remains essential to constrain the broker itself. Pin changes require updating both the approved destinations and the broker configuration.

Run `go test -race ./deploy/isolated/egress` for the policy, TLS forwarding and socket tests. All test traffic stays in memory or on loopback.

The optional `deploy/isolated/smoke-live.sh` integration test needs Linux, Docker Compose with `!reset` support and jq. Its build phase can fetch the pinned external build dependencies. The runtime test then disables networking even for the broker, verifies the provider overlay with a synthetic key, checks the packaged fixtures and restricted client, and logs in to the actual UI API over a temporary Unix socket. It performs no GitHub or model requests and removes its disposable stack afterward.
