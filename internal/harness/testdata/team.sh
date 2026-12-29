# Offline mixed-mode conformance script. All commands in this file are local.
set -eu
test "$1" = run
shift
while [ "$#" -gt 0 ]; do
    case "$1" in
        --json|--no-mcp|--no-web|--no-memory) shift ;;
        --model) model="$2"; shift 2 ;;
        --agent-model) child="$2"; shift 2 ;;
        --agents-max) workers="$2"; shift 2 ;;
        --agents-depth) test "$2" = 1; shift 2 ;;
        --git) test "$2" = local; shift 2 ;;
        --review) test "$2" = any; shift 2 ;;
        --mode) test "$2" = plan; shift 2 ;;
        --sandbox) test "$2" = docker=offline:fixture; shift 2 ;;
        --budget-usd) budget="$2"; shift 2 ;;
        --) test "$#" = 2 && test "$2" = -; break ;;
        *) exit 5 ;;
    esac
done
test "$child" = "$model=review"
test "$HEIMDALLM_API_KEY" = "fixture-provider-key"
test -z "${REVIEWER_CHATGPT_FILE:-}${GITHUB_TOKEN:-}${OPENAI_API_KEY:-}${HEIMDALLM_API_KEY_FILE:-}"
test ! -e "$HOME/.sleipnir"
test "$SLEIPNIR_HOME" = "$HOME/state"
test -d "$SLEIPNIR_HOME"
test ! -e "$SLEIPNIR_HOME/probe"
touch "$SLEIPNIR_HOME/probe"
test "$PWD" != "$HOME"
read -r input
test "$input" = "workers=$workers"
case "$model" in
    heimdallm/example/over) price=1000 ;;
    heimdallm/example/pause) exec sleep 20 ;;
    heimdallm/example/reject) echo "fixture-provider-key" >&2; exit 8 ;;
    heimdallm/example/echo) printf '{"type":"text","agent":"review-1","text":"fixture-provider-key"}\n' ;;
    heimdallm/example/short) workers=$((workers-1)) ;;
    heimdallm/example/missing) skip=1 ;;
    heimdallm/example/mismatch) model=other ;;
    heimdallm/example/subscription) plan=true ;;
    heimdallm/example/team-*)
        # Meet at a barrier to establish concurrency without timing the run.
        parent=$(dirname "$HOME")
        slot=${model##*-}
        printf '%s %s %s\n' "$workers" "$budget" "$HOME" > "$parent/part-$slot"
        while [ ! -f "$parent/part-a" ] || [ ! -f "$parent/part-b" ] || [ ! -f "$parent/part-c" ]; do
            sleep 0.01
        done ;;
esac
printf '{"type":"response","agent":"main","model":"%s","stop":"end_turn","usage":{"input_tokens":20,"output_tokens":2}}\n' "$model"
i=1
while [ "$i" -le "$workers" ]; do
    if [ "${skip:-0}" = 0 ]; then
        printf '{"type":"text","agent":"review-%s","text":"worker %s"}\n' "$i" "$model"
    fi
    printf '{"type":"response","agent":"review-%s","model":"%s","stop":"end_turn","usage":{"input_tokens":10,"output_tokens":1}}\n' "$i" "${model#heimdallm/}"
    i=$((i+1))
done
printf '{"type":"result","text":"coordinator %s","plan":%s,"cost_usd":%s,"list_usd":0,"steps":1,"usage":{"input_tokens":20,"output_tokens":2},"error":""}\n' "$model" "${plan:-false}" "${price:-0.25}"
