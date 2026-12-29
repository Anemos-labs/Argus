#!/bin/sh
# Synthetic offline probes. This helper refuses every model command.
case "$*" in
    version) echo "sleipnir v1.22.2" ;;
    "run --help")
        printf '  -%s\n' json model agents-max agents-depth review no-mcp no-web no-memory no-agents no-recon budget-usd >&2
        printf '  -agent-model value\n    MODEL=review\n  -git string\n    local\n  -sandbox string\n    docker\n  -mode string\n    plan\n' >&2
        printf '  -effort string\n    low | medium | high\n' >&2 ;;
    *) exit 2 ;;
esac
