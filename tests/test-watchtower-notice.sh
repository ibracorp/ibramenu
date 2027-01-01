#!/bin/bash
# Regression test: Watchtower is no longer maintained. The menu says so before
# it installs or runs it, says what to do when moving to IBRAMENU 3, and does
# nothing unless the person chooses to continue.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

cp "$repo_root/ibramenu.sh" "$app_root/"
mkdir "$sandbox/motd"
sed -i -e "s|/opt/ibracorp/ibramenu|$app_root|g" -e "s|/opt/ibracorp/|$sandbox/|g" \
    -e "s|/etc/update-motd.d|$sandbox/motd|g" "$app_root/ibramenu.sh" "$app_root/ibrafunc.sh"
echo 'IBRADISCLAIMER=accepted' >"$sandbox/IBRADISCLAIMER"
# Stands in for mdless: shows the page, as the real one does.
# shellcheck disable=SC2016
printf '#!/bin/bash\ncat "${@: -1}"\n' >"$stubs/mdless"
printf '#!/bin/bash\necho "docker $*" >>"%s/calls"\n' "$sandbox" >"$stubs/docker"

failed=0
fail() {
    echo "FAIL  $1"
    failed=1
}

watchtower="$app_root/MenuOptions/Submenu Docker/Submenu Watchtower"
# Opens the Watchtower menu, picks an option and answers its question.
choose() {
    rm -f "$sandbox/calls"
    reset_appdata
    printf '%b' "$1" | PATH="$stubs:$PATH" timeout 20 bash "$app_root/ibramenu.sh" "$watchtower/" 2>&1 || true
}
started() {
    grep -qE 'docker (run|compose up)' "$sandbox/calls" 2>/dev/null
}

number=0
for option in "Watchtower install on schedule" "Watchtower manual run"; do
    number=$((number + 1))
    [ -d "$watchtower/$option" ] || { fail "the option $option is gone"; continue; }

    output="$(choose "$number\nn\nx\n")"
    grep -q 'no longer maintained' <<<"$output" || fail "$option: the menu does not say that Watchtower is no longer maintained"
    grep -q 'IBRAMENU 3' <<<"$output" && grep -q 'docker compose down' <<<"$output" ||
        fail "$option: the menu does not say to remove Watchtower before moving to IBRAMENU 3"
    if started || [ -e "$appdata/watchtower" ]; then
        fail "$option: Watchtower starts although the answer was no"
    fi

    choose "$number\ny\nx\n" >/dev/null
    started || fail "$option: Watchtower cannot be chosen any more"
done

grep -q 'Watchtower is no longer maintained' "$repo_root/README.md" || fail "the README does not say that Watchtower is no longer maintained"

[ "$failed" -eq 0 ] && echo "ok    the menu and the README say that Watchtower is no longer maintained"
exit "$failed"
