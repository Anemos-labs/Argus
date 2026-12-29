#!/usr/bin/env bash
# Linux-only launcher. nft runs only inside the helper in a new, validated
# broker namespace. Never run nft, nsenter or firewall commands on the host.
set -euo pipefail
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
[[ "$(uname -s)" == Linux ]] || fail 'this deployment requires a local Linux Docker Engine'
local_docker
export ARGUS_UID=$argus_uid ARGUS_GID=$argus_gid ARGUS_HOME
ARGUS_GUARD_PARENT=$(stat -Lc '%d:%i' /proc/self/ns/net)
ARGUS_GUARD_ID=$(od -An -tx1 -N16 /dev/urandom | tr -d '[:space:]')
export ARGUS_GUARD_PARENT ARGUS_GUARD_ID
export ARGUS_GUARD_PROVIDER=default
egress_image=argus-egress:local
policy_image=argus-kernel:local

# The caller supplies only the ID of a just-created deployment-owned broker.
# Recheck Docker's effective settings and compare namespace IDs independently
# of the helper. Tests may only use network "none". Production uses "bridge".
identify_broker() {
    local id=$1 mode=$2 expected actual
    [[ "$id" =~ ^[0-9a-f]{64}$ && ( "$mode" == bridge || "$mode" == none ) ]] ||
        fail 'expected an isolated broker ID'
    expected="$ARGUS_GUARD_ID $ARGUS_UID:$ARGUS_GID $mode true false [ALL] 0 0 1 [guarded-broker]"
    actual=$(docker container inspect --format '{{index .Config.Labels "io.anemos.argus.guard"}} {{.Config.User}} {{.HostConfig.NetworkMode}} {{.State.Running}} {{.HostConfig.Privileged}} {{.HostConfig.CapDrop}} {{len .HostConfig.CapAdd}} {{len .HostConfig.PortBindings}} {{len .NetworkSettings.Networks}} {{.Config.Cmd}}' "$id")
    [[ "$actual" == "$expected" ]] || fail 'unexpected broker configuration'
    ARGUS_GUARD_TARGET=$(docker exec "$id" /argus-egress netns)
    [[ "$ARGUS_GUARD_TARGET" =~ ^[0-9]+:[0-9]+$ && "$ARGUS_GUARD_TARGET" != "$ARGUS_GUARD_PARENT" ]] ||
        fail 'broker must have an independent network namespace'
    export ARGUS_GUARD_TARGET
}

install_policy() {
    docker run --rm --pull never --init=false --network "container:$1" --ipc none --read-only \
        --user 0:0 --cap-drop ALL --cap-add NET_ADMIN --security-opt no-new-privileges=true \
        --memory 128m --memory-swap 128m --cpus 0.5 --pids-limit 48 --ulimit core=0:0 \
        -e ARGUS_GUARD_PARENT -e ARGUS_GUARD_TARGET -e ARGUS_GUARD_ID -e ARGUS_GUARD_PROVIDER \
        -e ARGUS_UID -e ARGUS_GID -e ARGUS_GITHUB_IPV4 -e ARGUS_API_IPV4 \
        -e ARGUS_OPENAI_IPV4 -e ARGUS_AUTH_IPV4 -e ARGUS_HEIMDALLM_IPV4 \
        -e HTTP_PROXY= -e http_proxy= -e HTTPS_PROXY= -e https_proxy= -e NO_PROXY= -e no_proxy= \
        -e FTP_PROXY= -e ftp_proxy= -e ALL_PROXY= -e all_proxy= \
        "$policy_image" install-policy
}

# Parse only the exact output format of the trusted resolver. Never source a pin
# file or pass its contents wholesale into a NET_ADMIN process.
read_pins() {
    local line key
    local -A seen=()
    unset ARGUS_GITHUB_IPV4 ARGUS_API_IPV4 ARGUS_OPENAI_IPV4 ARGUS_AUTH_IPV4 ARGUS_HEIMDALLM_IPV4
    while IFS= read -r line || [[ -n "$line" ]]; do
        [[ "$line" =~ ^ARGUS_(GITHUB|API|OPENAI|AUTH|HEIMDALLM)_IPV4=[0-9.,]+$ ]] ||
            fail 'invalid destination pin file'
        key=${line%%=*}
        [[ -z "${seen[$key]:-}" ]] || fail 'duplicate pin variable'
        seen[$key]=1
        export "${line?}"
    done < "$1"
    [[ -n "${ARGUS_GITHUB_IPV4:-}" && -n "${ARGUS_API_IPV4:-}" &&
        -n "${ARGUS_OPENAI_IPV4:-}" && -n "${ARGUS_AUTH_IPV4:-}" ]] || fail 'missing required destination pin'
    if [[ "$ARGUS_GUARD_PROVIDER" == heimdallm ]]; then
        [[ -n "${ARGUS_HEIMDALLM_IPV4:-}" ]] || fail 'missing Heimdallm pin'
    elif [[ -n "${ARGUS_HEIMDALLM_IPV4:-}" ]]; then
        fail 'the Heimdallm destination requires explicit opt-in'
    fi
}

build_images() {
    local root target=$1
    root=$(cd -- "$here/../.." && pwd -P)
    docker build -f "$here/Dockerfile.live" --target egress -t "$egress_image" "$root"
    docker build -f "$here/Dockerfile.kernel" -t "$policy_image" "$root"
    docker build -f "$here/Dockerfile.live" --target "$target" --build-arg "ARGUS_VERSION=${ARGUS_VERSION:-dev}" -t "argus-$target:local" "$root"
}

# A repeatable check with no bridge and no outside traffic. Use disposable
# identities and new, private socket storage. No service data or login is used.
check_kernel() {
    local opts id relay dir
    dir=$(mktemp -d)
    id=''
    relay=''
    trap 'if [[ -n "$relay" ]]; then docker container rm --force "$relay" >/dev/null; fi
          if [[ -n "$id" ]]; then docker container rm --force "$id" >/dev/null; fi
          rm -r -- "$dir"' EXIT
    export ARGUS_GITHUB_IPV4=1.1.1.1 ARGUS_API_IPV4=8.8.8.8 ARGUS_OPENAI_IPV4=1.1.1.1 ARGUS_AUTH_IPV4=8.8.8.8
    unset ARGUS_HEIMDALLM_IPV4
    if [[ "$ARGUS_GUARD_PROVIDER" == heimdallm ]]; then export ARGUS_HEIMDALLM_IPV4=9.9.9.9; fi
    opts=(--pull never --network none --user "$argus_uid:$argus_gid" --cap-drop ALL
          --security-opt no-new-privileges=true --read-only --ipc none --memory 128m --pids-limit 48)
    id=$(docker run -d "${opts[@]}" --label "io.anemos.argus.guard=$ARGUS_GUARD_ID" \
        --mount "type=bind,src=$dir,dst=/run/argus-egress" -e ARGUS_GUARD_PARENT -e ARGUS_GUARD_ID -e ARGUS_GUARD_PROVIDER \
        -e ARGUS_GITHUB_IPV4 -e ARGUS_API_IPV4 -e ARGUS_OPENAI_IPV4 -e ARGUS_AUTH_IPV4 -e ARGUS_HEIMDALLM_IPV4 \
        "$egress_image" guarded-broker)
    identify_broker "$id" none
    [[ ! -S "$dir/proxy.sock" ]] || fail 'unguarded proxy started'
    # Simulate a host-namespace mismatch *inside this disposable namespace*.
    if ARGUS_GUARD_PARENT=$ARGUS_GUARD_TARGET install_policy "$id" 2>/dev/null; then
        fail 'accepted launcher namespace'
    fi
    if ARGUS_GUARD_TARGET=$ARGUS_GUARD_PARENT install_policy "$id" 2>/dev/null; then
        fail 'accepted wrong namespace'
    fi
    [[ ! -S "$dir/proxy.sock" ]] || fail 'invalid proof opened the proxy'
    install_policy "$id"
    relay=$(docker run -d "${opts[@]}" --mount "type=bind,src=$dir,dst=/run/argus-egress,readonly" "$egress_image" bridge)
    docker exec "$relay" /argus-egress ready
    docker container restart --time 2 "$id" >/dev/null
    identify_broker "$id" none
    for _ in {1..3}; do
        if docker exec "$relay" /argus-egress ready 2>/dev/null; then
            fail 'a restarted broker reused stale verification'
        fi
    done
    printf 'Kernel policy verified in a disposable loopback-only namespace. Restart closed the proxy.\n'
    exit 0
}

profile=default
select_profile() {
    case "$1" in
        --heimdallm) profile=heimdallm ;;
        --managed) profile=managed ;;
        *) fail 'select exactly one of --heimdallm or --managed' ;;
    esac
    # Both provider profiles need the same broker policy. Only the reviewer
    # mount and its credential management mode differ.
    export ARGUS_GUARD_PROVIDER=heimdallm
}

case "${1:-}" in
    build) build_images live; exit ;;
    build-fileonly) build_images fileonly; exit ;;
    check)
        [[ $# -le 2 ]] || fail 'usage: kernel.sh check [--heimdallm | --managed]'
        if [[ $# == 2 ]]; then select_profile "$2"; fi
        check_kernel
        ;;
    up|up-fileonly)
        [[ $# == 2 || $# == 3 ]] || fail 'expected a pin file and at most one provider profile'
        if [[ $# == 3 ]]; then select_profile "$3"; fi
        [[ "$profile" != managed || "$1" == up-fileonly ]] || fail '--managed requires up-fileonly'
        read_pins "$2"
        if [[ "$1" == up-fileonly ]]; then
            # Compose interpolates live.yml before the overlay removes this key.
            export ARGUS_SANDBOX_IMAGE=unused-file-only
        elif [[ ! "${ARGUS_SANDBOX_IMAGE:-}" =~ ^([a-z0-9][a-z0-9._:/-]*@)?sha256:[0-9a-f]{64}$ ]]; then
            fail 'set ARGUS_SANDBOX_IMAGE to the approved worker image digest'
        fi
        ;;
    down)
        # Every profile uses the same project and services. No overlay, pin
        # file, worker digest or provider key is needed to stop the stack.
        export ARGUS_GITHUB_IPV4=disabled ARGUS_API_IPV4=disabled ARGUS_OPENAI_IPV4=disabled
        export ARGUS_AUTH_IPV4=disabled ARGUS_SANDBOX_IMAGE=disabled
        ;;
    *) fail 'usage: kernel.sh build | build-fileonly | check [--heimdallm | --managed] | up PINS [--heimdallm] | up-fileonly PINS [--heimdallm | --managed] | down' ;;
esac

# Compose interpolates the base file before applying !reset. The external
# network is removed by the overlay and never connected.
export ARGUS_EGRESS_NETWORK=unused-guarded-network
compose=(docker compose --env-file /dev/null -p argus-guarded -f "$here/live.yml")
if [[ "$1" == up-fileonly ]]; then compose+=(-f "$here/fileonly.yml"); fi
if [[ "$profile" != default ]]; then compose+=(-f "$here/$profile.yml"); fi
compose+=(-f "$here/kernel.yml")
"${compose[@]}" config --quiet
[[ -d "$ARGUS_HOME" ]] || fail 'prepare the private service directory first'
exec 9< "$ARGUS_HOME"
flock -n 9 || fail 'another deployment is in progress'

stop_owned() {
    local ids=$1 id
    [[ -n "$ids" ]] || return 0
    for id in $ids; do
        [[ "$(docker container inspect --format '{{index .Config.Labels "io.anemos.argus.home"}}' "$id")" == "$ARGUS_HOME" ]] ||
            fail 'refusing to stop a different service'
    done
    "${compose[@]}" down
}
existing=$("${compose[@]}" ps --all --quiet)
if [[ "$1" == down ]]; then
    stop_owned "$existing"
    exit
fi
[[ -z "$existing" ]] || fail 'stop the previous guarded deployment before starting a fresh one'
command -v curl >/dev/null || fail 'curl is required for local verification'
private_dir "$ARGUS_HOME"
check_token
admin_socket_path=$ARGUS_HOME/run/admin.sock
for path in run state work auth egress webhook; do private_dir "$ARGUS_HOME/$path"; done
if [[ "$1" == up-fileonly ]]; then
    private_dir "$ARGUS_HOME/auth/locks"
    if [[ "$profile" == managed ]]; then private_dir "$ARGUS_HOME/providers"; fi
else
    private_dir "$ARGUS_HOME/engine"
fi
if curl -q --silent --fail --noproxy '*' --max-time 2 --unix-socket "$admin_socket_path" -o /dev/null http://127.0.0.1/healthz; then
    fail 'stop the running admin service before reusing its state'
fi
# The launcher registers this function with the EXIT trap.
# shellcheck disable=SC2329
rollback_guard() {
    local current ids
    current=$("${compose[@]}" ps --all --quiet broker)
    if [[ -n "$current" && "$(docker container inspect --format '{{index .Config.Labels "io.anemos.argus.guard"}}' "$current")" == "$ARGUS_GUARD_ID" ]]; then
        ids=$("${compose[@]}" ps --all --quiet)
        stop_owned "$ids"
    fi
}
trap 'rollback_guard' EXIT
start=("${compose[@]}" up --pull never --no-build --no-deps --no-recreate --detach)
"${start[@]}" broker
broker_id=$("${compose[@]}" ps --quiet broker)
identify_broker "$broker_id" bridge
install_policy "$broker_id"
printf 'Fresh broker namespace verified. Enabling the private bridge.\n'
"${start[@]}" --wait --wait-timeout 45 bridge
"${start[@]}" reviewer
reviewer_id=$("${compose[@]}" ps --all --quiet reviewer)
# Allow time for the file-only startup check before the sockets are created.
for _ in {1..45}; do
    [[ "$(docker container inspect --format '{{.State.Running}}' "$reviewer_id")" == true ]] ||
        fail 'reviewer exited during startup'
    if [[ -S "$ARGUS_HOME/webhook/github.sock" ]] &&
        status=$(curl -q --silent --fail --noproxy '*' --max-time 2 --unix-socket "$admin_socket_path" \
            -o /dev/null --write-out '%{http_code}' http://127.0.0.1/healthz) && [[ "$status" == 200 ]]; then
        trap - EXIT
        printf 'Argus is serving on its private sockets. Check operator and worker readiness in the UI.\n'
        exit 0
    fi
    sleep 1
done
fail 'the reviewer did not become healthy'
