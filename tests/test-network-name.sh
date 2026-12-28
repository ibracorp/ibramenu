#!/bin/bash
# Regression test: an empty network name, saved by the updater of version 2.4
# when someone presses Enter, must not break installing apps.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

failed=0
check() {
    local config
    echo "dockernet=$1" >"$app_root/.profile"
    reset_appdata
    config="$(resolved_config "$app_root/MenuOptions/Submenu Tools/Dozzle/Dozzle.sh" '' || true)"
    if ! grep -qx "    name: $2" <<<"$config"; then
        echo "FAIL  with the saved name '$1', apps do not use the network $2"
        failed=1
    fi
}

check '' ibranet
check ibranet ibranet
check mynet mynet

[ "$failed" -eq 0 ] && echo "ok    apps always have a network"
exit "$failed"
