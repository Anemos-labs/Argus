# Managed Sleipnir browser login

The file-only image contains `/usr/local/bin/argus-login`. The Argus admin server starts this helper with private pipes for one browser sign-in. The existing SSH-forwarded admin connection receives the redirect. The helper opens no listening socket, launches no browser and requests no model list.

## Process contract

The only argument is a canonical decimal port from 1024 through 65535. The server creates a fresh directory owned by the service with mode `0700`, sets it as both the working directory and absolute `HOME`, and supplies `HTTPS_PROXY=http://127.0.0.1:18080`. The helper checks that the directory is empty. It has no option for an issuer, API URL, existing login file or alternate output path.

The protocol uses newline-delimited JSON. Each input line contains one named string and fits within 16 KiB including its newline. Keep both pipes private. Do not log the browser address, callback, account details or staged profile.

| Helper event | Server reply | Action |
| --- | --- | --- |
| `authorize` with `url` | `callback` | Open the issuer URL in the admin browser. Send the exact returned loopback URL. |
| `confirm` | `email` | Ask the operator to enter the account email independently. The helper discloses no identity. |
| `saved` | None | Wait for exit status zero before accepting the staged file. |

The return address is exactly `http://127.0.0.1:PORT/auth/callback`. Its query contains single values for `state`, `code` and `client_id`. An optional `iss` must equal `https://auth.openai.com`. The helper pins the HTTPS origin for native discovery, authorization and exchange, refuses HTTP redirects and fixes the egress proxy independently of proxy bypass settings.

Sleipnir's `internal/chatgptauth.Login` owns the OAuth flow, including state, PKCE, nonce, issuer, audience and identity checks. The adapter supplies `LoginIO.Open`, `Paste` and `Confirm`. Confirmation requires a nonempty native email and an exact case-insensitive match after trimming whitespace. Only then does native login write `./chatgpt.json` atomically. The helper checks for a regular, single-link file owned by the service with mode `0600` before emitting `saved`. Failure returns a nonzero exit status without diagnostics. The server owns cancellation, session authorization, cleanup on every path and promotion into the active profile.

## Build and verification

The [compatibility builder](../deploy/fileonly/compat/login.go) works on a disposable copy of `github.com/anemos-labs/sleipnir@v1.22.2` after verifying its pinned module checksum. A Go build overlay named `argus-login.json` supplies the alternate receiver and command. Every edited upstream call site must match exactly once. The normal Sleipnir CLI builds without this overlay. The existing binary digest check, upstream license and provenance remain in the file-only image.

The [confined image stage](../deploy/isolated/Dockerfile.live) runs the adapter tests and builds the helper with network access disabled. To reproduce those checks locally with the pinned public modules and Go toolchain already cached, use a fresh temporary directory for staging.

```sh
export GOPROXY=off GOWORK=off CGO_ENABLED=0
stage=$(mktemp -d)
module="$(go env GOMODCACHE)/github.com/anemos-labs/sleipnir@v1.22.2"
go test -buildvcs=false ./deploy/fileonly/compat/...
go run -buildvcs=false ./deploy/fileonly/compat "$module" "$stage/src" "$stage/out"
cmp "$module/internal/chatgptauth/login.go" "$stage/src/internal/chatgptauth/login.go"
go test -C "$stage/src" -mod=readonly -trimpath -buildvcs=false \
  -overlay=argus-login.json -run '^TestArgus' -count=1 -timeout=45s \
  ./cmd/argus-login ./internal/chatgptauth
go build -C "$stage/src" -mod=readonly -trimpath -buildvcs=false \
  -overlay=argus-login.json -ldflags='-s -w -buildid=' \
  -o "$stage/out/argus-login" ./cmd/argus-login
```

The test transport answers discovery and token requests in process. Synthetic exchanges exercise confirmation, declined and incomplete sign-ins, callback validation, issuer restrictions, malformed messages and staging permissions. An in-memory listener verifies native browser and paste selection and fails if managed mode requests a listener. These checks do not use a real account or establish live provider availability.
