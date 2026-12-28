#!/bin/bash
# Installs Traefik with the real installer and checks that it uses its settings,
# passes web traffic to another container, and still works after a restart.
#
# For CI or a disposable machine only: it starts and removes containers, and uses
# ports 80, 8080 and 8443. Needs a Docker server and sudo.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

for name in Traefik traefik-test-app; do
    if docker container inspect "$name" >/dev/null 2>&1; then
        echo "FAIL  a container named $name already exists. Use a disposable machine."
        exit 1
    fi
done

# Use the real Docker here. The other system commands stay replaced.
ln -sf "$real_docker" "$stubs/docker"
avoid_port_443
docker network inspect ibranet >/dev/null 2>&1 || docker network create ibranet >/dev/null
trap 'docker rm -f Traefik traefik-test-app >/dev/null 2>&1 || true; sudo rm -rf "$sandbox"' EXIT

script="$app_root/MenuOptions/Submenu Networking/Traefik/Traefik.sh"
# Never ask Let's Encrypt for a certificate from a test.
sed -i 's|https://acme[^ "]*|https://127.0.0.1:1/directory|' "$script"

failed=0
fail() {
    echo "FAIL  $1"
    failed=1
}

# The label is the one Compose adds. Traefik builds the web address from it.
docker run -d --name traefik-test-app --network ibranet --label traefik.enable=true \
    --label com.docker.compose.service=testapp traefik/whoami >/dev/null

reset_appdata
resolved_config "$script" 'example.test\nme@example.test\nnot-a-real-token\n' >/dev/null ||
    fail "the installer did not create a valid Compose file"

wait_for_app() {
    local answer=000
    for _ in $(seq 20); do
        answer="$(curl -sk -o /dev/null -m 3 -w '%{http_code}' --noproxy testapp.example.test \
            --resolve testapp.example.test:8443:127.0.0.1 https://testapp.example.test:8443/ || true)"
        [ "$answer" = 200 ] && break
        sleep 1
    done
    [ "$answer" = 200 ] || fail "$1, the app behind Traefik answers $answer instead of 200"
}

wait_for_app "after installing"
docker restart Traefik >/dev/null 2>&1 || true
wait_for_app "after a restart"

[ "$(docker inspect -f '{{.RestartCount}}' Traefik)" = 0 ] || fail "Traefik keeps restarting"
redirect="$(curl -s -o /dev/null -m 3 -w '%{http_code} %{redirect_url}' --noproxy testapp.example.test \
    --resolve testapp.example.test:80:127.0.0.1 http://testapp.example.test/ || true)"
[[ "$redirect" == 30[18]" https://testapp.example.test/" ]] || fail "HTTP is not sent to HTTPS ($redirect)"
logs="$(docker logs Traefik 2>&1)"
grep -iE 'deprecated|field not found' <<<"$logs" | sort -u && fail "Traefik rejects or warns about its settings"

if [ "$failed" -eq 0 ]; then
    echo "ok    Traefik starts, serves an app over HTTPS and survives a restart"
else
    docker ps -a --filter name=Traefik --format '{{.Names}}: {{.Status}} {{.Ports}}'
    explain_failed_start 80 8443 8080
    tail -5 <<<"$logs" | cut -c1-300
fi
exit "$failed"
