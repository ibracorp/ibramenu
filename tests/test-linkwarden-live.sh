#!/bin/bash
# Installs Linkwarden with the real installer, checks that it starts and fills
# its database, then installs it again and checks that the data is still there.
#
# For CI or a disposable machine only: it starts and removes containers, and uses
# port 8099. Needs a Docker server and sudo.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

if [ -n "$(docker ps -aq --filter label=com.docker.compose.project=linkwarden)" ]; then
    echo "FAIL  Linkwarden is already installed. Use a disposable machine."
    exit 1
fi

# Use the real Docker here. The other system commands stay replaced.
ln -sf "$real_docker" "$stubs/docker"
docker network inspect ibranet >/dev/null 2>&1 || docker network create ibranet >/dev/null
compose=(docker compose -f "$appdata/Linkwarden/compose.yaml")
trap '"${compose[@]}" down >/dev/null 2>&1 || true; sudo rm -rf "$sandbox"' EXIT

failed=0
install_and_check() {
    local answer=000
    resolved_config "$app_root/MenuOptions/Submenu Tools/Linkwarden/Linkwarden.sh" '' >/dev/null || true
    for _ in $(seq 60); do
        answer="$(curl -sL -o /dev/null -m 5 -w '%{http_code}' http://127.0.0.1:8099/login || true)"
        [ "$answer" = 200 ] && break
        sleep 2
    done
    if [ "$answer" != 200 ]; then
        echo "FAIL  $1, Linkwarden answers $answer instead of 200"
        "${compose[@]}" ps -a || true
        explain_failed_start 8099
        "${compose[@]}" logs --tail 15 || true
        failed=1
    fi
}
database() { "${compose[@]}" exec -T postgres psql -U postgres -tAc "$1"; }

reset_appdata
install_and_check "after installing"
if [ "$(database "select count(*) from information_schema.tables where table_name = 'Link'" || true)" != 1 ]; then
    echo "FAIL  Linkwarden did not set up its database"
    failed=1
fi

database "create table keep_me (id int)" >/dev/null || failed=1
install_and_check "after installing again"
if ! database "select count(*) from keep_me" >/dev/null; then
    echo "FAIL  installing again lost the data"
    failed=1
fi

[ "$failed" -eq 0 ] && echo "ok    Linkwarden starts and keeps its data"
exit "$failed"
