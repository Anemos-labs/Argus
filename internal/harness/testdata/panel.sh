# Synthetic panel session. All operations are local, inside temporary test data.
set -eu
test "$1" = run
shift
json= agents= recon= mcp= web= memory=
while [ "$#" -gt 0 ]; do
    case "$1" in
        --json) json="${json}x"; shift ;;
        --no-agents) agents="${agents}x"; shift ;;
        --no-recon) recon="${recon}x"; shift ;;
        --no-mcp) mcp="${mcp}x"; shift ;;
        --no-web) web="${web}x"; shift ;;
        --no-memory) memory="${memory}x"; shift ;;
        --model) model="$2"; shift 2 ;;
        --effort) effort="$2"; shift 2 ;;
        --git) git="$2"; shift 2 ;;
        --mode) mode="$2"; shift 2 ;;
        --sandbox) sandbox="$2"; shift 2 ;;
        --budget-usd) budget="$2"; shift 2 ;;
        --) test "$#" = 2 && test "$2" = -; break ;;
        *) exit 2 ;;
    esac
done
test "$json" = x && test "$agents" = x && test "$recon" = x
test "$mcp" = x && test "$web" = x && test "$memory" = x
test "$model" = chatgpt/gpt-6.3-astra
test "$effort" = medium
test "$git" = local && test "$mode" = plan
test "$sandbox" = docker=offline:fixture
test -z "${GITHUB_TOKEN:-}${GH_TOKEN:-}${REVIEWER_CHATGPT_FILE:-}${HEIMDALLM_API_KEY:-}${OPENAI_API_KEY:-}${SLEIPNIR_MODEL:-}"
test "$SLEIPNIR_HOME" = "$HOME/state"
test -d "$SLEIPNIR_HOME" && test -L "$HOME/.sleipnir"
test ! -e "$SLEIPNIR_HOME/started"
: > "$SLEIPNIR_HOME/started"
root=${HOME%/*}
test "$PWD" = "$root/src"
read -r role behavior team
case "$role" in main|panel-[0-9][0-9]) ;; *) exit 3 ;; esac
# The final line is deliberately unterminated. Reject additional lines.
if IFS= read -r goal; then exit 3; fi
test "$goal" = "private goal for $role"

# Each shell appends one short record per transition. The Go test replays the
# events in write order, so it sees the actual first wave and all later peaks.
# A scan across separate slot directories cannot take an atomic snapshot.
printf 'start %s\n' "$role" >> "$root/events"
trap 'printf "stop %s\n" "$role" >> "$root/events"' EXIT
# Noclobber keeps retries fatal, including simultaneous duplicate starts.
set -C
printf '%s\n%s\n' "$HOME" "$budget" > "$root/start-$role"
if [ "$role" = main ]; then
    set -- "$root"/done-panel-*
    test "$#" -eq "$team"
fi
case "$behavior" in
    parallel|sibling)
        # The first wave cannot pass unless all eight slots are in use.
        while :; do
            set -- "$root"/start-panel-*
            test "$#" -ge 8 && break
            sleep 0.01
        done ;;
esac
case "$behavior" in
    pause) exec sleep 30 ;;
    sibling)
        test "$role" = panel-01 && exit 4
        exec sleep 30 ;;
esac

printf '%s\n' '{"type":"text","agent":"main","text":"progress"}'
printf '%s\n' '{"type":"response","agent":"main","stop":"tool_use","usage":{"input_tokens":4,"cache_read_tokens":2,"cache_write_5m_tokens":1,"output_tokens":1}}'
printf '%s\n' '{"type":"tool_start","agent":"main","name":"read"}'
printf '%s\n' '{"type":"tool_end","agent":"main","name":"read","error":false,"output":"opaque sample"}'
case "$behavior" in
    missing) exit 0 ;;
    child) printf '%s\n' '{"type":"response","agent":"worker","usage":{"output_tokens":3}}'; exit 0 ;;
    drift) printf '%s\n' '{"type":"notice","agent":"main","message":"reasoning effort adjusted"}'; exit 0 ;;
    early) printf '%s\n' 'private diagnostic' >&2; exit 8 ;;
esac

printf '%s\n' '{"type":"text","agent":"main","text":"{\"temporary\":true}"}'
printf '%s\n' '{"type":"response","agent":"main","stop":"end_turn","usage":{"input_tokens":6,"cache_read_tokens":2,"cache_write_1h_tokens":1,"output_tokens":3}}'
session="fixture-$role"
answer='{\"role\":\"'"$role"'\"}'
plan=true
cost=0
case "$behavior" in
    duplicate) session=duplicate ;;
    duplicate-main) session=fixture-panel-01 ;;
    noid) session= ;;
    blank) answer=' ' ;;
    empty) answer='{}' ;;
    prose) answer='private diagnostic' ;;
    route) plan=false ;;
    charge) cost=0.25 ;;
    no-billing) cost=null ;;
esac
printf '{"type":"result","session":"%s","text":"%s","plan":%s,"steps":2,"cost_usd":%s,"list_usd":0.125,"usage":{"input_tokens":10,"cache_read_tokens":4,"cache_write_5m_tokens":1,"cache_write_1h_tokens":1,"output_tokens":4},"stop":"end_turn","error":""}\n' "$session" "$answer" "$plan" "$cost"
if [ "$behavior" = failed ]; then
    printf '%s\n' 'private diagnostic' >&2
    exit 1
fi
: > "$root/done-$role"
