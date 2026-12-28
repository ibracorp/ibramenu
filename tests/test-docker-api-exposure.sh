#!/bin/bash
# Regression test: Dockerproxy gives other containers limited access to the
# Docker API. That API has no login, so it must stay on the Docker network and
# never be published on the host.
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

reset_appdata
config="$(resolved_config "$app_root/MenuOptions/Submenu Networking/Dockerproxy/Dockerproxy.sh" '')"

grep -qE '^    ports:|network_mode: host' <<<"$config" && fail "Dockerproxy is reachable from outside Docker"
grep -qE '^      ibranet:' <<<"$config" || fail "Dockerproxy is not on the Docker network"
grep -qE '^      POST: "0"' <<<"$config" || fail "Dockerproxy allows changes"
grep -q 'http://' "$sandbox/install.log" && fail "The installer shows a web address that does not exist"

# No other app may publish the Docker API ports either.
while IFS= read -r -d '' script; do
    reset_appdata
    if ! config="$(resolved_config "$script" 'test\ntest\ntest\n')"; then
        fail "$(basename "$script" .sh) has no valid Compose configuration"
    elif grep -qE '(target: |published: ")237[56]' <<<"$config"; then
        fail "$(basename "$script" .sh) publishes the Docker API"
    fi
done < <(builder_installers)

[ "$failed" -eq 0 ] && echo "ok    the Docker API is not published"
exit "$failed"
