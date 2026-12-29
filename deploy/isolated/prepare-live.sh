#!/usr/bin/env bash
# Prepare empty data paths. No GitHub App or ChatGPT login is copied or read.
set -euo pipefail
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
dirs=(auth egress webhook work)
if [[ $# == 0 ]]; then
    dirs+=(engine)
elif [[ $# == 1 && "$1" == --file-only ]]; then
    dirs+=(auth/locks)
else
    fail 'usage: prepare-live.sh [--file-only]'
fi
bash "$here/prepare.sh"
for dir in "${dirs[@]}"; do
    private_dir "$ARGUS_HOME/$dir"
done
printf 'Prepared live data paths. See docs/isolation.md before enabling egress, sandboxing or authentication.\n'
