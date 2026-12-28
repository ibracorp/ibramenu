#!/bin/bash
# Starts the finished program in an empty folder and checks it from the outside:
# the web interface, setup, sign-in, private data, a new password and a second start.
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
get_any() { curl -s --noproxy 127.0.0.1 "http://$address$1" "${@:2}"; } # also prints the answer to a refused request
# post PATH JSON: sends the JSON, keeps the cookie and prints the answer.
post() {
    curl -s --noproxy 127.0.0.1 -c "$work/cookies" -H 'Content-Type: application/json' \
        -d "$2" "http://$address/api/v1/$1"
}
session() { curl -s --noproxy 127.0.0.1 -b "$work/cookies" "http://$address/api/v1/session"; }
expect() { # expect WHAT TEXT ANSWER
    grep -qF "$2" <<<"$3" || { echo "FAIL  $1: $3"; exit 1; }
}

start
grep -q '"status":"ok"' "$work/health"
page="$(get /)"
script="$(grep -oE '/assets/[^"]+\.js' <<<"$page" | head -1)"
[ -n "$script" ] || { echo "FAIL  the web interface is not in the program"; exit 1; }
get "$script" >/dev/null || { echo "FAIL  the page's script is missing"; exit 1; }
[ "$(stat -c %a "$work/data")" = 700 ] || { echo "FAIL  other users can open the data folder"; exit 1; }

code="$(sed -n 's/.*"setup code"=//p' "$work/log")"
[ -n "$code" ] || { echo "FAIL  the log has no setup code"; cat "$work/log"; exit 1; }
password="correct horse battery"
expect "wrong setup code" '"error"' "$(post setup "{\"code\":\"wrong\",\"name\":\"ada\",\"password\":\"$password\"}")"
expect "setup" '"signed-in"' "$(post setup "{\"code\":\"$code\",\"name\":\"ada\",\"password\":\"$password\"}")"
[ "$(stat -c %a "$work/data/secret.key")" = 600 ] || { echo "FAIL  other users can read the key file"; exit 1; }
expect "Proxmox servers, signed out" 'Sign in first' "$(get_any /api/v1/proxmox)"
expect "Proxmox servers" '{"connections":[]}' "$(get_any /api/v1/proxmox -b "$work/cookies")"
IBRAMENU_LISTEN="$address" ./bin/ibramenu healthcheck || { echo "FAIL  healthcheck fails while the program runs"; exit 1; }
echo "memory in use: $(($(awk '/VmRSS/ {print $2}' "/proc/$pid/status") / 1024)) MB, program size: $(du -m bin/ibramenu | cut -f1) MB"
stop
! IBRAMENU_LISTEN="$address" ./bin/ibramenu healthcheck 2>/dev/null || { echo "FAIL  healthcheck passes while the program is stopped"; exit 1; }

start
! grep -q "setup code" "$work/log" || { echo "FAIL  there is a setup code after setup"; exit 1; }
expect "session after a restart" '"signed-in"' "$(session)"
new_password="$(IBRAMENU_DATA_DIR="$work/data" ./bin/ibramenu reset-password | sed -n 's/^New password: //p')"
expect "session after a new password" '"signed-out"' "$(session)"
expect "old password" '"error"' "$(post session "{\"name\":\"ada\",\"password\":\"$password\"}")"
expect "new password" '"signed-in"' "$(post session "{\"name\":\"ada\",\"password\":\"$new_password\"}")"
! grep -qF -e "$password" -e "$new_password" "$work/log" || { echo "FAIL  the log has a password"; exit 1; }
stop
echo "ok    the finished program works"
