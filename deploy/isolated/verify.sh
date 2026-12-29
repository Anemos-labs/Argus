#!/usr/bin/env bash
# Check the installed, offline container's effective Docker settings and health.
set -euo pipefail
# shellcheck source=deploy/isolated/common.sh
source "$(dirname -- "$0")/common.sh"
local_docker
check_token
admin_socket=$ARGUS_HOME/run/admin.sock

inspect() {
    docker container inspect --format "$1" "$ARGUS_CONTAINER"
}

case "$(inspect '{{index .Config.Labels "io.anemos.argus.service"}}')" in
    admin-run|admin-compose) ;;
    *) fail 'the selected container is not an offline Argus service' ;;
esac

expect() {
    [[ "$(inspect "$1")" == "$2" ]] || fail "unexpected Docker setting $1"
}

expect '{{.Config.User}}' "$argus_uid:$argus_gid"
expect '{{.HostConfig.PidMode}} {{.HostConfig.UTSMode}}' ' '
expect '{{len .HostConfig.VolumesFrom}} {{len .HostConfig.Links}}' '0 0'
expect '{{.HostConfig.NetworkMode}} {{len .HostConfig.PortBindings}} {{len .NetworkSettings.Ports}}' 'none 0 0'
expect '{{.HostConfig.Privileged}} {{.HostConfig.ReadonlyRootfs}} {{.HostConfig.IpcMode}}' 'false true none'
expect '{{.HostConfig.CapDrop}} {{len .HostConfig.CapAdd}} {{len .HostConfig.Devices}}' '[ALL] 0 0'
expect '{{.HostConfig.SecurityOpt}}' '[no-new-privileges=true]'
expect '{{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{.HostConfig.PidsLimit}}' '1000000000 536870912 128'
expect '{{len .HostConfig.Tmpfs}}' '1'
tmpfs=$(inspect '{{index .HostConfig.Tmpfs "/tmp"}}')
for option in noexec nodev nosuid; do
    [[ ",$tmpfs," == *",$option,"* ]] || fail "missing $option on temporary filesystem"
done

expected=$(printf '%s\n' \
    "$ARGUS_HOME/run /var/lib/argus/run true" \
    "$ARGUS_HOME/state /var/lib/argus/state true" \
    "$admin_token /run/secrets/argus-admin false" | LC_ALL=C sort)
mounts=$(inspect '{{range .Mounts}}{{if ne .Type "tmpfs"}}{{println .Source .Destination .RW}}{{end}}{{end}}' | sed '/^$/d' | LC_ALL=C sort)
[[ "$mounts" == "$expected" ]] || fail 'unexpected Docker mounts'

for _ in {1..30}; do
    if [[ "$(inspect '{{.State.Running}} {{.State.Restarting}}')" == 'true false' &&
          -S "$admin_socket" && ! -L "$admin_socket" &&
          "$(stat -c '%u:%a' -- "$admin_socket")" == "$argus_uid:600" ]] &&
       [[ "$(curl -q --silent --noproxy '*' --unix-socket "$admin_socket" --max-time 2 \
           --output /dev/null --write-out '%{http_code}' http://127.0.0.1/healthz)" == 200 ]]; then
        printf 'Argus healthy on a private Unix socket. No TCP ports, no network, no engine mount.\n'
        exit 0
    fi
    sleep 0.5
done
fail 'health or socket permission check failed'
