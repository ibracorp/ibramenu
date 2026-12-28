#!/bin/bash
# Starts the finished program in an empty folder and checks it from the outside:
# the web interface, the API, private data, a clean stop and a second start.
# Build it first with: make build
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

work="$(mktemp -d)"
pid=""
trap '[ -z "$pid" ] || kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
address="127.0.0.1:18090"

start() {
    IBRAMENU_LISTEN="$address" IBRAMENU_DATA_DIR="$work/data" ./bin/ibramenu 2>"$work/log" &
    pid=$!
    for _ in $(seq 50); do
        curl -sf --noproxy 127.0.0.1 "http://$address/api/v1/health" >"$work/health" && return
        sleep 0.1
    done
    echo "FAIL  the program does not answer"
    cat "$work/log"
    exit 1
}
stop() {
    kill -TERM "$pid"
    wait "$pid" || { echo "FAIL  the program did not stop cleanly"; cat "$work/log"; exit 1; }
    pid=""
}
get() { curl -sf --noproxy 127.0.0.1 "http://$address$1"; }

start
grep -q '"status":"ok"' "$work/health"
page="$(get /)"
script="$(grep -oE '/assets/[^"]+\.js' <<<"$page" | head -1)"
[ -n "$script" ] || { echo "FAIL  the web interface is not in the program"; exit 1; }
get "$script" >/dev/null || { echo "FAIL  the page's script is missing"; exit 1; }
[ "$(stat -c %a "$work/data")" = 700 ] || { echo "FAIL  other users can open the data folder"; exit 1; }
echo "memory in use: $(($(awk '/VmRSS/ {print $2}' "/proc/$pid/status") / 1024)) MB, program size: $(du -m bin/ibramenu | cut -f1) MB"
stop
start
stop
echo "ok    the finished program works"
