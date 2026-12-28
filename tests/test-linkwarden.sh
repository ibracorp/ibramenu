#!/bin/bash
# Regression test: Linkwarden shares a private network with its database, and
# installing it again keeps the database version, passwords and address.
#
# Needs bash and the Docker Compose plugin. See lib/installer-sandbox.sh.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

script="$app_root/MenuOptions/Submenu Tools/Linkwarden/Linkwarden.sh"
folder="$appdata/Linkwarden"
failed=0
check() {
    if grep -qE "$2" <<<"$config"; then return; fi
    echo "FAIL  $1"
    failed=1
}

reset_appdata
config="$(resolved_config "$script" '')"
sed -n '/^  linkwarden:/,/^  postgres:/p' <<<"$config" | grep '^      default:' >/dev/null || { echo "FAIL  Linkwarden is not on the network of its database"; failed=1; }
check "the database version is not fixed" 'image: postgres:16$'
check "the database has no password" 'POSTGRES_PASSWORD: [0-9a-f]{48}$'
check "Linkwarden has no secret" 'NEXTAUTH_SECRET: [0-9a-f]{64}$'
check "the address does not use the published port" 'NEXTAUTH_URL: http://.*:8099/api/v1/auth$'
[ "$(grep -c '^      ibranet: null' <<<"$config")" = 1 ] || { echo "FAIL  only Linkwarden may join the shared network"; failed=1; }
[ "$(stat -c %a "$folder/.env")" = 600 ] || { echo "FAIL  other users can read the passwords"; failed=1; }

# An install that someone repaired by hand, with an older database.
reset_appdata
mkdir -p "$folder/pgdata"
echo 15 >"$folder/pgdata/PG_VERSION"
printf 'POSTGRES_PASSWORD=old-password\nNEXTAUTH_SECRET=old-secret\nNEXTAUTH_URL=https://links.example.test/api/v1/auth\n' >"$folder/.env"
config="$(resolved_config "$script" '')"
check "installing again changes the database version" 'image: postgres:15$'
check "installing again changes the database password" 'POSTGRES_PASSWORD: old-password$'
check "installing again changes the secret" 'NEXTAUTH_SECRET: old-secret$'
check "installing again changes the address" 'NEXTAUTH_URL: https://links.example.test/api/v1/auth$'

# An install whose database never started.
reset_appdata
mkdir -p "$folder/pgdata"
echo 'POSTGRES_PASSWORD=saved-password' >"$folder/.env"
config="$(resolved_config "$script" '')"
check "a usable password is replaced" 'POSTGRES_PASSWORD: saved-password$'
echo 'POSTGRES_PASSWORD=p@ss/word' >"$folder/.env"
rm "$folder/compose.yaml"
config="$(resolved_config "$script" '')"
check "a password that breaks the database address is kept" 'POSTGRES_PASSWORD: [0-9a-f]{48}$'

[ "$failed" -eq 0 ] && echo "ok    Linkwarden can reach its database and keeps its settings"
exit "$failed"
