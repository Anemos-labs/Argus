#!/usr/bin/env bash
# Package the three Linux/amd64 images on a trusted build machine.
set -euo pipefail
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
root=$(cd -- "$here/../.." && pwd -P)
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
[[ $# == 2 && "$1" =~ ^[a-z0-9][a-z0-9._-]{0,63}$ ]] ||
    fail 'usage: release-build.sh VERSION NEW_DIRECTORY'
version=$1
out=$(realpath -m -- "$2")
[[ ! -e "$out" && "$out/" != "$root/"* && "$out/" != "$ARGUS_HOME/"* ]] ||
    fail 'choose a new directory outside the checkout and the service data'
local_docker
roles=(egress kernel fileonly)
refs=()
for role in "${roles[@]}"; do
    ref="argus-$role:release-$version"
    prior=$(docker image ls --no-trunc --quiet "$ref")
    [[ -z "$prior" ]] || fail 'release tag already exists on this builder'
    refs+=("$ref")
done

mkdir -- "$out"
install -m 0700 "$here"/{common,kernel,verify-fileonly,release-install}.sh "$out/"
install -m 0600 "$here"/{live,fileonly,heimdallm,managed,kernel}.yml "$out/"
for i in "${!roles[@]}"; do
    role=${roles[i]}
    ref=${refs[i]}
    recipe=(-f "$here/Dockerfile.live" --target "$role" --build-arg "ARGUS_VERSION=$version")
    if [[ "$role" == kernel ]]; then recipe=(-f "$here/Dockerfile.kernel"); fi
    docker build --load --platform linux/amd64 --provenance=false --sbom=false "${recipe[@]}" -t "$ref" "$root"
    id=$(docker image inspect --format '{{.Id}}' "$ref")
    [[ "$id" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'expected an immutable image ID'
    printf '%s %s\n' "$ref" "$id" >> "$out/images.txt"
done
docker image save --output "$out/images.tar" "${refs[@]}"
(
    cd -- "$out"
    sha256sum images.tar images.txt release-install.sh common.sh kernel.sh verify-fileonly.sh \
        live.yml fileonly.yml heimdallm.yml managed.yml kernel.yml > SHA256SUMS
    printf 'Keep the following manifest digest in the trusted release record.\n'
    sha256sum SHA256SUMS
)
