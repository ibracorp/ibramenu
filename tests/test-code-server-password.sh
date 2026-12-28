#!/bin/bash
# Regression test: Code Server can edit files as root, so its installer must
# always set a password, keep it on reinstall and store it where only root can
# read it.
#
# Needs bash, openssl and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

installer="$app_root/MenuOptions/Submenu Tools/Code-Server/Code-Server.sh"
compose_file="$appdata/code-server/compose.yaml"

fail() {
    echo "FAIL  $1"
    exit 1
}

# Prints the password that the container would receive.
installed_password() {
    resolved_config "$installer" '' | sed -n 's/^ *PASSWORD: "\{0,1\}\([^"]*\)"\{0,1\}$/\1/p'
}

reset_appdata
first="$(installed_password)"
[ "${#first}" -ge 32 ] || fail "Code Server was installed without a strong password"
grep -q "Password: $first" "$sandbox/install.log" || fail "The password is not shown after installing"
[ "$(stat -c %a "$compose_file")" = 600 ] || fail "Other users can read the password"

[ "$(installed_password)" = "$first" ] || fail "Reinstalling changed the password"

reset_appdata
[ "$(installed_password)" != "$first" ] || fail "Two new installs got the same password"

# An older install has no password and a file that everyone can read.
reset_appdata
mkdir -p "$(dirname "$compose_file")"
printf 'services: {}\n' >"$compose_file"
chmod 644 "$compose_file"
[ -n "$(installed_password)" ] || fail "Reinstalling did not add a password"
[ "$(stat -c %a "$compose_file")" = 600 ] || fail "Other users can read the password after reinstalling"

# Without a password the installer must stop, not install an open editor.
printf '#!/bin/bash\nexit 1\n' >"$stubs/openssl"
chmod +x "$stubs/openssl"
reset_appdata
if resolved_config "$installer" '' >/dev/null 2>&1; then
    fail "Code Server was installed after password creation failed"
fi

echo "ok    Code Server always has a password"
