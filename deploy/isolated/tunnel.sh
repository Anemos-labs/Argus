#!/usr/bin/env bash
# Stay in the foreground so that closing this process closes the UI tunnel.
set -euo pipefail
if [[ $# -lt 1 || $# -gt 2 || "$1" == -* ]]; then
    printf 'Usage: %s USER@HOST [LOCAL_PORT]\n' "$0" >&2
    exit 2
fi
host=$1
port=${2:-7381}
opts=(-a -x -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -o ServerAliveCountMax=3)
socket=${ARGUS_REMOTE_SOCKET:-}
if [[ -z "$socket" ]]; then
    socket=$(ssh "${opts[@]}" -T "$host" 'printf "%s" "$HOME/.local/share/argus/run/admin.sock"')
fi
if [[ ! "$socket" =~ ^/[A-Za-z0-9_./-]+/admin\.sock$ || ! "$port" =~ ^[1-9][0-9]{3,4}$ || "$port" -gt 65535 ]]; then
    printf 'Invalid socket or local port\n' >&2
    exit 2
fi
printf 'Opening Argus at http://127.0.0.1:%s/ while this tunnel remains open.\n' "$port"
exec ssh "${opts[@]}" -N -T -L "127.0.0.1:$port:$socket" "$host"
