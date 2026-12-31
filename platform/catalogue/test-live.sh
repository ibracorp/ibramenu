#!/bin/bash
# Starts every recipe, or the ones named, with real Docker and waits until the
# app answers at its health address. Then removes the app, its data and its
# images again, so that the disk does not fill up.
#
#   ./test-live.sh             every recipe in apps/
#   ./test-live.sh sonarr      only Sonarr
#
# For CI or a disposable machine: it starts containers, uses the apps' default
# ports and creates the Docker network "ibranet". Needs Go, Docker and sudo.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

go build -o /tmp/ibramenu-catalogue ./cmd/catalogue
docker network inspect ibranet >/dev/null 2>&1 || docker network create ibranet >/dev/null

apps=("$@")
if [ ${#apps[@]} -eq 0 ]; then
    for folder in apps/*/; do apps+=("$(basename "$folder")"); done
fi

# Some of GitHub's machines run a program of their own on port 443, which
# stopped Nginx Proxy Manager now and then. This checks that an app starts,
# not which port it has, so a default port that is taken on this machine is
# swapped for a free one.
free_ports() {
    local name port spare
    while IFS='=' read -r name port; do
        grep -q "\${$name}:" "$work/compose.yaml" || continue
        sudo ss -ltnuH 2>/dev/null | awk '{print $5}' | grep -q ":$port\$" || continue
        spare=$((20000 + port % 10000))
        echo "note  port $port is taken on this machine, so $app gets $spare for $name"
        sed -i -e "s/^$name=$port\$/$name=$spare/" -e "/^IBRAMENU_HEALTH_URL=/s/:$port\//:$spare\//" "$work/.env"
    done < <(grep -E '^[A-Z][A-Z0-9_]*=[0-9]+$' "$work/.env")
}

# If an app does not start, say what holds the ports and try once more.
again() {
    echo "note  $app did not start. These listen on this machine:"
    sudo ss -ltnpH 2>/dev/null | awk '{print "        " $4 " " $6}' || true
    sleep 10
    (cd "$work" && docker compose up -d --quiet-pull --force-recreate)
}

failed=0
for app in "${apps[@]}"; do
    work="$(mktemp -d)"
    /tmp/ibramenu-catalogue setup -test "apps/$app" "$work"
    free_ports
    url="$(sed -n 's/^IBRAMENU_HEALTH_URL=//p' "$work/.env")"
    seconds="$(sed -n 's/^IBRAMENU_START_SECONDS=//p' "$work/.env")"

    # As IBRAMENU will: hand each storage folder to the app's user.
    owner="$(sed -n 's/^PUID=//p' "$work/.env"):$(sed -n 's/^PGID=//p' "$work/.env")"
    for folder in $(sed -n 's/^[A-Z0-9_]*=\(\.\/.*\)$/\1/p' "$work/.env"); do
        sudo chown -R "$owner" "$work/$folder"
    done

    # An app that needs something outside the server, such as a domain name,
    # cannot be started here. Docker Compose must still accept its files.
    needs="$(sed -n "s/^IBRAMENU_NEEDS=//p" "$work/.env" | tr -d "'")"

    answer=000
    if [ -n "$needs" ]; then
        if (cd "$work" && docker compose config -q); then
            echo "skip  $app is set up but not started. It needs: $needs"
            answer=200
        fi
        url="Docker Compose, which must accept its files"
        seconds=0
    elif ! (cd "$work" && docker compose up -d --quiet-pull) && ! again; then
        url="${url:-its start}"
    elif [ -z "$url" ]; then
        # An app without a web address: its containers must still run after a while.
        sleep 20
        all="$(cd "$work" && docker compose ps -a -q | wc -l)"
        running="$(cd "$work" && docker compose ps --status running -q | wc -l)"
        [ "$all" -gt 0 ] && [ "$all" -eq "$running" ] && answer=200
        url="a check that its $all container(s) keep running"
        seconds=20
    else
        for _ in $(seq $((seconds / 2))); do
            answer="$(curl -s -o /dev/null -m 5 -w '%{http_code}' "$url" || true)"
            [ "$answer" -ge 200 ] && [ "$answer" -lt 400 ] && break
            sleep 2
        done
    fi
    if [ "$answer" -ge 200 ] && [ "$answer" -lt 400 ]; then
        [ -n "$needs" ] || echo "ok    $app answers $answer at $url"
    else
        echo "FAIL  $app answers $answer at $url, within $seconds seconds"
        (cd "$work" && docker compose ps -a && docker compose logs --tail 30) || true
        failed=1
    fi
    (cd "$work" && docker compose down --volumes --rmi all >/dev/null 2>&1) || true
    sudo rm -rf "$work"
done
exit "$failed"
