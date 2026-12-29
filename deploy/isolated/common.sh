# shellcheck shell=bash
# Shared settings for the Linux host. No .env file or admin token is sourced.
set -euo pipefail
umask 077

fail() {
    printf 'Argus: %s\n' "$*" >&2
    exit 1
}

ARGUS_HOME=${ARGUS_HOME:-"$HOME/.local/share/argus"}
ARGUS_CONTAINER=${ARGUS_CONTAINER:-argus}
argus_uid=$(id -u)
argus_gid=$(id -g)

[[ "$argus_uid" != 0 && "$argus_gid" != 0 ]] || fail 'use a non-root account with Docker access'
[[ "$ARGUS_CONTAINER" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,62}$ ]] || fail 'invalid container name'
[[ "$ARGUS_HOME" =~ ^/[a-zA-Z0-9_./-]+$ && "${#ARGUS_HOME}" -le 90 ]] ||
    fail 'ARGUS_HOME must be a short absolute Linux path without spaces'
[[ "$ARGUS_HOME" == "$(realpath -m -- "$ARGUS_HOME")" && "$ARGUS_HOME" != */ && ! -L "$ARGUS_HOME" ]] ||
    fail 'ARGUS_HOME must be a real directory'

admin_token=$ARGUS_HOME/admin.token

private_dir() {
    local path=$1
    [[ ! -L "$path" ]] || fail 'unexpected symlink in Argus data directories'
    mkdir -p -- "$path"
    [[ -d "$path" && "$(stat -c '%u:%a' -- "$path")" == "$argus_uid:700" ]] ||
        fail "$path must be owned by this user with permissions 0700"
}

check_token() {
    [[ -f "$admin_token" && ! -L "$admin_token" &&
        "$(stat -c '%u:%a:%s:%h' -- "$admin_token")" == "$argus_uid:600:65:1" ]] ||
        fail 'expected a private admin.token from prepare.sh'
}

# Avoid contacting a daemon on another host or applying host binds there.
local_docker() {
    local endpoint=${DOCKER_HOST:-}
    if [[ -z "$endpoint" || -n "${DOCKER_CONTEXT:-}" ]]; then
        endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
    fi
    [[ "$endpoint" == unix:///* ]] || fail 'use the local Docker daemon over a Unix socket'
    docker version --format '{{.Server.Version}}' >/dev/null
}
