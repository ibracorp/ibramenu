#!/bin/bash
# Regression test: files in which the menu saves a password or token can only be
# read by root, and the Supporter token is not passed as a command argument.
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

# Prints files under a folder that hold a filled-in secret and are too open.
open_secrets() {
    find "$1" -type f ! -perm 600 -exec grep -lE \
        '(TOKEN|_token|PASSWORD|PASS|SECRET_KEY|SECRET|password) ?[=:] ?[^ $"{]' {} + || true
}

printf '#!/bin/bash\necho generated-secret\n' >"$stubs/pwgen"
chmod +x "$stubs/pwgen"
menu="$app_root/MenuOptions"
checked=0
while IFS= read -r -d '' script; do
    reset_appdata
    # The SWAG container creates this folder on a real system.
    [[ "$script" == */Swag.sh ]] && mkdir -p "$appdata/Swag/dns-conf"
    resolved_config "$script" 'typed\ntyped\ntyped\n' >/dev/null || fail "$(basename "$script" .sh) did not install"
    open="$(open_secrets "$appdata")"
    [ -z "$open" ] || fail "$(basename "$script" .sh) lets every user read: ${open//$sandbox/}"
    checked=$((checked + 1))
done < <(
    builder_installers
    printf '%s\0' "$menu/Submenu Security/Authentik/Authentik.sh" "$menu/Submenu Tools/Linkwarden/Linkwarden.sh"
)

# Installing Traefik again closes files left open by an earlier version.
reset_appdata
mkdir -p "$appdata/Traefik"
touch "$appdata/Traefik/compose.yaml" "$appdata/Traefik/.env"
chmod 644 "$appdata/Traefik/compose.yaml" "$appdata/.traefik.env"
resolved_config "$menu/Submenu Networking/Traefik/Traefik.sh" 'typed\ntyped\ntyped\n' >/dev/null
[ -z "$(open_secrets "$appdata")" ] || fail "installing Traefik again leaves its token open"

# The password for the media share.
mkdir -p "$sandbox/root" "$sandbox/etc"
smb="$menu/Submenu Media Services/Media SMB mount/Media SMB mount.sh"
sed -i -e "s|/root/|$sandbox/root/|g" -e "s|/etc/fstab|$sandbox/etc/fstab|g" -e "s|/mnt/media|$sandbox/media|g" "$smb"
(cd "$(dirname "$smb")" && printf 'typed\ntyped\ntyped\ntyped\n' | PATH="$stubs:$PATH" bash "$smb" >/dev/null 2>&1) || true
[ -s "$sandbox/root/.storage_credentials" ] || fail "the media share password was not saved"
[ -z "$(open_secrets "$sandbox/root")" ] || fail "every user can read the media share password"

# The Supporter token: saved privately, and never visible as an argument.
script="$menu/Submenu Extra Menus/Supporter Menu/Supporter Menu.sh"
sed -i "s|/opt/ibracorp/|$sandbox/|g" "$script"
printf '#!/bin/bash\n' >"$app_root/ibramenu.sh"
printf '#!/bin/bash\necho "$*" >>"%s/arguments"\ncat >/dev/null\necho validated\n' "$sandbox" >"$stubs/curl"
printf '#!/bin/bash\necho "$*" >>"%s/arguments"\nmkdir -p "${@: -1}"\n' "$sandbox" >"$stubs/git"
chmod +x "$app_root/ibramenu.sh" "$stubs/git"
printf 'typed-token\n' | PATH="$stubs:$PATH" bash "$script" >/dev/null 2>&1
[ "$(stat -c %a "$sandbox/token")" = 600 ] || fail "every user can read the Supporter token"
PATH="$stubs:$PATH" bash "$script" >/dev/null 2>&1 </dev/null
grep -q 'clone' "$sandbox/arguments" || fail "the Supporter Menu was not downloaded"
grep -q 'typed-token' "$sandbox/arguments" && fail "the Supporter token is visible in the list of running commands"

[ "$failed" -eq 0 ] && echo "ok    saved passwords and tokens are private ($checked installers)"
exit "$failed"
