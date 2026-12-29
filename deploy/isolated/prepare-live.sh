#!/usr/bin/env bash
# Prepare empty data paths. No GitHub App or ChatGPT login is copied or read.
set -euo pipefail
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
# shellcheck source=deploy/isolated/common.sh
source "$here/common.sh"
bash "$here/prepare.sh"
for dir in auth egress engine webhook work; do
    private_dir "$ARGUS_HOME/$dir"
done
printf 'Prepared live data paths. See docs/isolation.md before enabling egress, sandboxing or authentication.\n'
