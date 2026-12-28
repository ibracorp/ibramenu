#!/bin/bash
# Regression test: every number shown in a menu can be chosen, however long the
# menu is, and anything else is refused.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

# Keep the menu's own files inside the sandbox too.
cp "$repo_root/ibramenu.sh" "$app_root/"
mkdir "$sandbox/motd"
sed -i -e "s|/opt/ibracorp/ibramenu|$app_root|g" -e "s|/opt/ibracorp/|$sandbox/|g" \
    -e "s|/etc/update-motd.d|$sandbox/motd|g" "$app_root/ibramenu.sh" "$app_root/ibrafunc.sh"
echo 'IBRADISCLAIMER=accepted' >"$sandbox/IBRADISCLAIMER"
reset_appdata

failed=0
menu="$sandbox/menu"

# Opens the test menu, gives the answers, and prints what the menu did.
use_menu() {
    printf '%b' "$1" | PATH="$stubs:$PATH" timeout 20 bash "$app_root/ibramenu.sh" "$menu/" 2>&1
}

for size in 1 9 10 12 23; do
    rm -rf "$menu"
    for number in $(seq -w "$size"); do
        mkdir -p "$menu/App $number"
        printf '#!/bin/bash\necho "started %s"\n' "$((10#$number))" >"$menu/App $number/App $number.sh"
        chmod +x "$menu/App $number/App $number.sh"
    done
    for choice in $(seq "$size"); do
        output="$(use_menu "$choice\n\nx\n" || true)"
        if ! grep -qx "started $choice" <<<"$output"; then
            echo "FAIL  menu with $size entries: choice $choice does not start its app"
            failed=1
        fi
    done
    for choice in 0 "$((size + 1))" 100 -1 abc; do
        output="$(use_menu "$choice\nx\n" || true)"
        if grep -q '^started' <<<"$output" || ! grep -q 'Not a valid choice' <<<"$output"; then
            echo "FAIL  menu with $size entries: choice $choice is not refused"
            failed=1
        fi
    done
done

# A long menu can also open a submenu and come back.
mkdir -p "$menu/Submenu Last/Inner"
printf '#!/bin/bash\necho "started inner"\n' >"$menu/Submenu Last/Inner/Inner.sh"
chmod +x "$menu/Submenu Last/Inner/Inner.sh"
output="$(use_menu '24\n1\n\nb\n5\n\nx\n' || true)"
if ! grep -qx 'started inner' <<<"$output" || ! grep -qx 'started 5' <<<"$output"; then
    echo "FAIL  a submenu in a long menu does not work"
    failed=1
fi

[ "$failed" -eq 0 ] && echo "ok    every menu choice works"
exit "$failed"
