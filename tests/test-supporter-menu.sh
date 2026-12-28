#!/bin/bash
# Regression test: the menu no longer sells the Supporter edition or shows links
# to pages that are gone, and people who already have a token can still use it.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

failed=0
fail() {
    echo "FAIL  $1"
    failed=1
}

if grep -rnE 'ibracorp\.io/memberships|docs\.ibracorp\.io/ibracorp|supporter-package' "$repo_root" \
    --include='*.sh' --exclude-dir=tests; then
    fail "these links lead to pages that no longer exist"
fi

script="$app_root/MenuOptions/Submenu Extra Menus/Supporter Menu/Supporter Menu.sh"
token="$sandbox/token"
sed -i "s|/opt/ibracorp/|$sandbox/|g" "$script"
printf '#!/bin/bash\necho "opened $1"\n' >"$app_root/ibramenu.sh"
printf '#!/bin/bash\nmkdir -p "${@: -1}"\n' >"$stubs/git"
chmod +x "$app_root/ibramenu.sh" "$stubs/git"
reset_appdata

supporter_menu() {
    printf '%b' "$1" | PATH="$stubs:$PATH" bash "$script" 2>&1
}

output="$(supporter_menu '\n')"
grep -q 'do not' <<<"$output" || fail "the menu does not say that nobody needs to buy a token"
grep -qiE 'purchase|checkout|perks' <<<"$output" && fail "the menu still sells the Supporter edition"
[ -e "$token" ] && fail "pressing Enter saves an empty token"

supporter_menu 'existing-token\n' >/dev/null
[ "$(cat "$token" 2>/dev/null)" = existing-token ] || fail "an existing token cannot be entered"

output="$(supporter_menu '\n')"
grep -q 'not accepted' <<<"$output" || fail "a rejected token is not explained"
[ "$(cat "$token")" = existing-token ] || fail "going back changes the saved token"

# Answer the way GitHub does when a token gives access.
printf '#!/bin/bash\necho validated\n' >"$stubs/curl"
output="$(supporter_menu '')"
grep -q "opened .*ibramenu-supporter/MenuOptions/" <<<"$output" || fail "a valid token does not open the menu"

[ "$failed" -eq 0 ] && echo "ok    the Supporter Menu sells nothing and still accepts existing tokens"
exit "$failed"
