#!/usr/bin/env bash
# Package a minimal image for a Linux Docker host without contacting any registry.
set -euo pipefail
umask 077
if [[ $# -lt 1 || $# -gt 2 ]]; then
    printf 'Usage: %s OUTPUT.tar [amd64|arm64]\n' "$0" >&2
    exit 2
fi
root=$(cd -- "$(dirname -- "$0")/../.." && pwd -P)
out=$(realpath -m -- "$1")
arch=${2:-$(go env GOHOSTARCH)}
case "$arch" in
    amd64|arm64) ;;
    *) printf 'Unsupported architecture %s\n' "$arch" >&2; exit 2 ;;
esac
ctx=$(mktemp -d)
trap 'rm -rf -- "$ctx"' EXIT
cd "$root"
version=${ARGUS_VERSION:-}
if [[ -z "$version" && -e .git ]] && command -v git >/dev/null; then
    version=$(git rev-parse --short=12 HEAD)
    if [[ -n "$(git status --porcelain --untracked-files=normal -- go.mod go.sum cmd/reviewer internal)" ]]; then
        version=$version-dirty
    fi
fi
version=${version:-dev}
if [[ ! "$version" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]]; then
    printf 'Expected a short revision or release tag in ARGUS_VERSION\n' >&2
    exit 2
fi
GOPROXY=off GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
    go build -buildvcs=false -trimpath -ldflags="-s -w -buildid= -X main.version=$version" -o "$ctx/reviewer" ./cmd/reviewer
digest=$(sha256sum "$ctx/reviewer" | cut -d ' ' -f 1)
tag=argus-admin:${digest:0:24}
DOCKER_BUILDKIT=1 docker build --platform "linux/$arch" --network none --pull=false \
    --build-arg SOURCE=offline --build-arg SOURCE_DATE_EPOCH=0 --build-arg ARGUS_VERSION="$version" --provenance=false \
    --file Dockerfile --tag "$tag" "$ctx"
docker image save --output "$ctx/archive.tar" "$tag"
sha=$(sha256sum "$ctx/archive.tar" | cut -d ' ' -f 1)
printf '%s  %s\n' "$sha" "$tag" > "$ctx/manifest"
mv -- "$ctx/archive.tar" "$out"
mv -- "$ctx/manifest" "$out.sha256"
printf 'Built %s and %s.sha256 for linux/%s at %s\n' "$out" "$out" "$arch" "$version"
