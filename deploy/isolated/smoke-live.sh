#!/usr/bin/env bash
# Build the real runtime images, then start the complete stack with synthetic
# credentials and every network interface (including the broker) disabled.
set -euo pipefail
umask 077
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
tmp=$(mktemp -d /tmp/argus-stack.XXXXXXXX)
suffix=${tmp##*.}
project=argus-stack-${suffix,,}
export ARGUS_HOME=$tmp/data
export ARGUS_CONTAINER=$project
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
local_docker
command -v jq >/dev/null || fail 'jq is required for live image smoke checks'

export ARGUS_UID=$argus_uid ARGUS_GID=$argus_gid ARGUS_VERSION=integration
export ARGUS_SANDBOX_IMAGE=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export ARGUS_EGRESS_NETWORK=$project
# These satisfy address parsing. The broker has no route, even if the test fails.
export ARGUS_GITHUB_IPV4=1.1.1.1 ARGUS_API_IPV4=1.1.1.1
export ARGUS_CHATGPT_IPV4=1.1.1.1 ARGUS_AUTH_IPV4=1.1.1.1 ARGUS_HEIMDALLM_IPV4=1.1.1.1
base=(docker compose --env-file /dev/null -p "$project" -f "$here/live.yml")
stack=("${base[@]}" -f "$here/heimdallm.yml" -f "$tmp/offline.yml")
cat > "$tmp/offline.yml" <<YAML
services:
  broker:
    networks: !reset []
    network_mode: none
    image: $project-egress:test
  bridge:
    image: $project-egress:test
  reviewer:
    image: $project-reviewer:test
    cpus: 1
networks: !reset {}
YAML
started=false
cleanup() {
    if [[ "$started" == true ]]; then
        "${stack[@]}" down
    fi
    docker image rm "$project-egress:test" "$project-reviewer:test" >/dev/null 2>&1 || true
    rm -r -- "$tmp"
}
trap cleanup EXIT

bash "$here/prepare-live.sh"
printf 'synthetic-only\n' > "$ARGUS_HOME/heimdallm.key"
chmod 0400 "$ARGUS_HOME/heimdallm.key"
"${base[@]}" config --format json | jq -e '
  .services.broker.command == ["broker"] and
  .services.broker.environment.ARGUS_HEIMDALLM_IPV4 == null and
  .services.reviewer.environment.HEIMDALLM_API_KEY_FILE == null and
  (.services.reviewer.volumes | all(.target != "/run/secrets/heimdallm"))
' >/dev/null || fail 'unexpected provider in default profile'
"${stack[@]}" config --format json | jq -e '
  .services.broker.command == ["broker-heimdallm"] and
  .services.broker.network_mode == "none" and
  .services.bridge.network_mode == "none" and
  .services.reviewer.network_mode == "service:bridge" and
  (.services.reviewer.volumes | any(.target == "/run/secrets/heimdallm" and .read_only))
' >/dev/null || fail 'unexpected smoke test topology'

"${stack[@]}" build broker reviewer
started=true
"${stack[@]}" up -d --no-build --pull never
"${stack[@]}" exec -T bridge /argus-egress ready
for role in broker bridge reviewer; do
    id=$("${stack[@]}" ps -q "$role")
    pid=$(docker container inspect --format '{{.State.Pid}}' "$id")
    [[ "$(awk -F: 'NR>2 {gsub(" ","",$1); print $1}' "/proc/$pid/net/dev")" == lo ]] ||
        fail "unexpected interface in $role"
done
"${stack[@]}" exec -T reviewer sh -es <<'IN_REVIEWER'
    test -f "$HEIMDALLM_API_KEY_FILE"
    test ! -w "$HEIMDALLM_API_KEY_FILE"
    test -z "$HEIMDALLM_API_KEY"
    test ! -e /var/run/docker.sock
    test -n "$(find "$REVIEWER_BENCH_CORPUS" -name case.json -print -quit)"
    if docker info >/dev/null 2>&1; then exit 1; fi
    sleipnir version
IN_REVIEWER

ui=(curl -q --noproxy '*' --max-time 5 -sS --unix-socket "$ARGUS_HOME/run/admin.sock")
hook=(curl -q --noproxy '*' --max-time 5 -sS --unix-socket "$ARGUS_HOME/webhook/github.sock")
origin=http://127.0.0.1:7381
for _ in {1..25}; do
    if [[ -S "$ARGUS_HOME/webhook/github.sock" ]]; then break; fi
    sleep 0.5
done
[[ "$("${hook[@]}" -o /dev/null -w '%{http_code}' "$origin/api/state")" == 404 ]] ||
    fail 'the webhook server exposed an admin endpoint'
[[ "$("${ui[@]}" -o /dev/null -w '%{http_code}' "$origin/api/state")" == 401 ]] ||
    fail 'the admin server did not require login'
jq -cn --rawfile fixture "$admin_token" '{token:($fixture|rtrimstr("\n"))}' |
    "${ui[@]}" --fail -H "Origin: $origin" -H 'Content-Type: application/json' -H 'X-Argus: 1' \
        --cookie-jar "$tmp/cookie" --data-binary @- -o /dev/null "$origin/api/login"
"${ui[@]}" --fail --cookie "$tmp/cookie" "$origin/api/state" |
    jq -e '.system | .version == "integration" and .heimdallm and
           (.engine | not) and (.github | not) and (.offline | not)' >/dev/null
printf 'Argus live image smoke checks passed without model or GitHub traffic.\n'
