#!/usr/bin/env bash
# Exercise a disposable offline deployment. Never remove pre-existing services.
set -euo pipefail
umask 077
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
tmp=$(mktemp -d /tmp/argus-smoke.XXXXXXXX)
export ARGUS_HOME=$tmp/data
export ARGUS_CONTAINER=argus-smoke-${tmp##*.}
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
local_docker
cleanup() {
    if [[ "$(docker container inspect --format '{{index .Config.Labels "io.anemos.argus.home"}}' "$ARGUS_CONTAINER" 2>/dev/null)" == "$ARGUS_HOME" ]]; then
        docker container rm -f "$ARGUS_CONTAINER" >/dev/null
    fi
    rm -rf -- "$tmp"
}
trap cleanup EXIT

bash "$here/build.sh" "$tmp/admin.tar"
bash "$here/install.sh" "$tmp/admin.tar"
admin_inode=$(stat -c %i "$admin_token")
touch "$ARGUS_HOME/state/.smoke-test"
pid=$(docker container inspect --format '{{.State.Pid}}' "$ARGUS_CONTAINER")
[[ "$(awk '/^CapEff:/ {print $2}' "/proc/$pid/status")" =~ ^0+$ ]] || fail 'effective process capabilities'
[[ "$(awk '/^NoNewPrivs:/ {print $2}' "/proc/$pid/status")" == 1 ]] || fail 'process may gain privileges'
[[ "$(awk '/^Seccomp:/ {print $2}' "/proc/$pid/status")" == 2 ]] || fail 'missing seccomp filter'
[[ "$(awk -F: 'NR>2 {gsub(" ","",$1); print $1}' "/proc/$pid/net/dev")" == lo ]] || fail 'unexpected network device'
curl -q --fail --silent --noproxy '*' --unix-socket "$ARGUS_HOME/run/admin.sock" \
    --max-time 5 -o "$tmp/index" http://127.0.0.1/
grep -qi 'argus' "$tmp/index" || fail 'missing admin UI'

# A damaged archive must be rejected before it can affect the running service.
cp "$tmp/admin.tar.sha256" "$tmp/damaged.tar.sha256"
printf 'damaged' > "$tmp/damaged.tar"
if bash "$here/install.sh" "$tmp/damaged.tar" 2>/dev/null; then
    fail 'invalid checksum accepted'
fi
[[ "$(docker container inspect --format '{{.State.Pid}}' "$ARGUS_CONTAINER")" == "$pid" ]] ||
    fail 'failed archive disturbed the running instance'

docker container restart "$ARGUS_CONTAINER" >/dev/null
bash "$here/verify.sh"
bash "$here/install.sh" "$tmp/admin.tar"
[[ "$(stat -c %i "$admin_token")" == "$admin_inode" && -f "$ARGUS_HOME/state/.smoke-test" ]] ||
    fail 'lost persistent token or state on upgrade'
printf 'Argus Docker smoke checks passed.\n'
