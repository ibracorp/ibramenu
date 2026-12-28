#!/bin/bash
# Installs real apps with the real installers and checks that they run and answer
# while AppArmor is protecting them.
#
# For CI or a disposable machine only: it starts and removes containers, and uses
# the apps' normal names and ports. Needs a Docker server with AppArmor and sudo.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

if [[ "$(docker info --format '{{.SecurityOptions}}')" != *name=apparmor* ]]; then
    echo "FAIL  this Docker server does not use AppArmor, so there is nothing to test"
    exit 1
fi

# Use the real Docker here. The other system commands stay replaced.
ln -sf "$real_docker" "$stubs/docker"
avoid_port_443
docker network inspect ibranet >/dev/null 2>&1 || docker network create ibranet >/dev/null

# Installer | container name | port
apps="Tools/Dozzle/Dozzle.sh|dozzle|9999
Tools/Homarr/Homarr.sh|homarr|7575
Networking/Uptime Kuma/Uptime Kuma.sh|uptime-kuma|3001
Networking/Nginx Proxy Manager/Nginx Proxy Manager.sh|npm|81
Media Services/Submenu Media Players/Jellyfin/Jellyfin.sh|jellyfin|8096
Media Services/Submenu The ARRs/Sonarr/Sonarr.sh|sonarr|8989
Media Services/Submenu Download Services/qbittorrent/qbittorrent.sh|qbittorrent|8080"

failed=0
while IFS='|' read -r script name port; do
    # Containers write to these folders as other users, so clean up with sudo.
    sudo rm -rf "$appdata"
    reset_appdata
    if docker container inspect "$name" >/dev/null 2>&1; then
        echo "FAIL  a container named $name already exists. Use a disposable machine."
        exit 1
    fi
    resolved_config "$app_root/MenuOptions/Submenu $script" '' </dev/null >/dev/null || true

    answer=000
    for _ in $(seq 45); do
        answer="$(curl -s -o /dev/null -m 3 -w '%{http_code}' "http://127.0.0.1:$port/" || true)"
        case "$answer" in 000 | 5*) sleep 2 ;; *) break ;; esac
    done
    pid="$(docker container inspect -f '{{.State.Pid}}' "$name" 2>/dev/null || echo 0)"
    profile="$(sudo cat "/proc/$pid/attr/current" 2>/dev/null || echo none)"

    case "$answer" in 000 | 5*) works=no ;; *) works=yes ;; esac
    if [ "$works" = yes ] && [ "$profile" = "docker-default (enforce)" ]; then
        echo "ok    $name answers ($answer) with $profile"
    else
        echo "FAIL  $name: web answer $answer, AppArmor $profile"
        tail -5 "$sandbox/install.log"
        explain_failed_start "$port" 80 8443
        docker logs --tail 15 "$name" 2>&1 || true
        failed=$((failed + 1))
    fi
    docker rm -f "$name" >/dev/null 2>&1 || true
done <<<"$apps"
sudo rm -rf "$appdata"

[ "$failed" -eq 0 ]
