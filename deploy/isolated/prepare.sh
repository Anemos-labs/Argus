#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=deploy/isolated/common.sh
source "$(dirname -- "$0")/common.sh"

for dir in "$ARGUS_HOME" "$ARGUS_HOME/run" "$ARGUS_HOME/state"; do
    private_dir "$dir"
done
if [[ ! -e "$admin_token" && ! -L "$admin_token" ]]; then
    tmp=$(mktemp "$ARGUS_HOME/.token.XXXXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    {
        od -An -N32 -tx1 /dev/urandom | tr -d '[:space:]'
        printf '\n'
    } > "$tmp"
    ln -T -- "$tmp" "$admin_token"
    rm -- "$tmp"
    trap - EXIT
fi
check_token
printf 'Argus data directory ready. The admin token remains in %s\n' "$admin_token"
