#!/bin/bash
# Regression test: apps keep Docker's AppArmor protection on normal servers. It
# is switched off only inside an LXC, where Docker often cannot load it, or when
# the user asks for that with IBRAMENU_APPARMOR=off.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

checked=0
failed=0

# Checks one installer: "on" expects no service to switch AppArmor off, and
# "off" expects every service to.
check() {
    local expected=$1 script=$2 config services unconfined
    checked=$((checked + 1))
    reset_appdata
    if ! config="$(resolved_config "$script" 'test\ntest\ntest\n')"; then
        echo "FAIL  $(basename "$script" .sh): no valid Compose configuration"
        failed=$((failed + 1))
        return
    fi
    services="$(grep -cE '^    image: ' <<<"$config")"
    unconfined="$(grep -cE '^      - apparmor[:=]unconfined' <<<"$config" || true)"
    if [ "$expected" = on ] && [ "$unconfined" -ne 0 ]; then
        echo "FAIL  $(basename "$script" .sh): AppArmor is off on a normal server"
        failed=$((failed + 1))
    elif [ "$expected" = off ] && [ "$unconfined" -eq 0 ]; then
        echo "FAIL  $(basename "$script" .sh): AppArmor is on, but $services services need it off"
        failed=$((failed + 1))
    fi
}

mapfile -d '' installers < <(
    grep -rlZE 'compose\.yaml|^app[[:space:]]*$' "$app_root/MenuOptions" --include='*.sh' | sort -z
)
[ "${#installers[@]}" -gt 0 ] || { echo "FAIL  no installers were found"; exit 1; }

for script in "${installers[@]}"; do
    check on "$script"
    FAKE_CONTAINER=lxc check off "$script"
done

FAKE_CONTAINER=lxc IBRAMENU_APPARMOR=on check on "${installers[0]}"
IBRAMENU_APPARMOR=off check off "${installers[0]}"

# No script may switch AppArmor off without going through the shared setting.
if grep -rnE 'apparmor[:=]unconfined' "$app_root/MenuOptions"; then
    echo "FAIL  the scripts above switch AppArmor off directly"
    failed=$((failed + 1))
fi

echo "${#installers[@]} installers, $checked checks, $failed failed"
[ "$failed" -eq 0 ]
