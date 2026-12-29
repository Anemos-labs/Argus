#!/usr/bin/env bash
# Install or replace a networkless admin container from a trusted build.sh archive.
set -euo pipefail
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
[[ $# == 1 ]] || fail 'usage: install.sh /path/to/image.tar'
archive=$1
[[ -f "$archive" && -f "$archive.sha256" ]] || fail 'both the archive and its .sha256 manifest are required'
read -r expected tag < "$archive.sha256"
[[ "$expected" =~ ^[0-9a-f]{64}$ && "$tag" =~ ^argus-admin:[0-9a-f]{24}$ ]] || fail 'invalid image manifest'
[[ "$(sha256sum -- "$archive" | cut -d ' ' -f 1)" == "$expected" ]] || fail 'image checksum mismatch'

local_docker
command -v curl >/dev/null || fail 'curl is required for the socket health check'
command -v flock >/dev/null || fail 'flock is required for serial upgrades'
bash "$here/prepare.sh"
exec 9< "$ARGUS_HOME"
flock -n 9 || fail 'another installation is in progress'

# Only replace a service this installer created against exactly this data root.
prior=''
if docker container inspect --format '{{.Id}}' "$ARGUS_CONTAINER" >/dev/null 2>&1; then
    info=$(docker container inspect --format '{{index .Config.Labels "io.anemos.argus.service"}} {{index .Config.Labels "io.anemos.argus.home"}} {{.Id}} {{.State.Running}}' "$ARGUS_CONTAINER")
    read -r role home prior was_running <<< "$info"
    [[ "$role" == admin-run && "$home" == "$ARGUS_HOME" ]] ||
        fail 'container name already in use by another deployment'
fi

docker image load --input "$archive" >/dev/null
[[ "$(docker image inspect --format '{{index .Config.Labels "io.anemos.argus.image"}} {{.Os}}' "$tag")" == 'admin-v1 linux' ]] ||
    fail 'this archive does not contain an offline Argus image'
[[ "$(docker image inspect --format '{{.Architecture}}' "$tag")" == "$(docker version --format '{{.Server.Arch}}')" ]] ||
    fail 'the image architecture must match the Docker host'

# Stage before stopping any existing service. Roll back the container if the
# replacement cannot boot or fails the isolation checks. State is preserved.
restoring=false
new_id=''
rollback() {
    local code=$?
    trap - EXIT
    if [[ -n "$new_id" ]]; then
        docker container rm -f "$new_id" >/dev/null || true
    fi
    if [[ "$restoring" == true ]]; then
        docker container rename "$prior" "$ARGUS_CONTAINER" 2>/dev/null || true
        if [[ "$was_running" == true ]]; then
            docker container start "$prior" >/dev/null || fail 'failed to restore the previous container'
        fi
        printf 'Argus deployment reverted to the previous image.\n' >&2
    fi
    exit "$code"
}
trap rollback EXIT
new_id=$(docker container create --pull=never --name "$ARGUS_CONTAINER-staged-$$" \
    --label io.anemos.argus.service=admin-run --label "io.anemos.argus.home=$ARGUS_HOME" \
    --user "$argus_uid:$argus_gid" --init --restart unless-stopped --stop-timeout 30 \
    --network none --ipc none --read-only --cap-drop ALL --security-opt no-new-privileges=true \
    --cpus 1 --memory 512m --memory-swap 512m --pids-limit 128 \
    --ulimit core=0:0 --ulimit nofile=1024:1024 \
    --log-driver local --log-opt max-file=3 --log-opt max-size=5m \
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777 \
    --mount "type=bind,src=$ARGUS_HOME/run,dst=/var/lib/argus/run" \
    --mount "type=bind,src=$ARGUS_HOME/state,dst=/var/lib/argus/state" \
    --mount "type=bind,src=$admin_token,dst=/run/secrets/argus-admin,readonly" \
    -e REVIEWER_SOCKET=/var/lib/argus/run/admin.sock -e REVIEWER_STATE=/var/lib/argus/state \
    -e REVIEWER_ADMIN_TOKEN_FILE=/run/secrets/argus-admin -e REVIEWER_WORK=/tmp/work \
    -e HTTP_PROXY= -e http_proxy= -e HTTPS_PROXY= -e https_proxy= -e NO_PROXY= -e no_proxy= \
    -e FTP_PROXY= -e ftp_proxy= -e ALL_PROXY= -e all_proxy= \
    -e GOMEMLIMIT=384MiB -e GOMAXPROCS=1 "$tag")
if [[ -n "$prior" ]]; then
    restoring=true
    docker container stop "$prior" >/dev/null
    docker container rename "$prior" "$ARGUS_CONTAINER-backup-$$"
fi
docker container rename "$new_id" "$ARGUS_CONTAINER"
docker container start "$new_id" >/dev/null
bash "$here/verify.sh"
trap - EXIT
if [[ -n "$prior" ]]; then
    docker container rm "$prior" >/dev/null
fi
