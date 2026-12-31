#!/bin/bash
# Starts the demo and opens every page of it in a real browser: see
# browser-test/run.mjs. The demo has made-up servers and keeps nothing.
# Build it first with: make build
#
# It uses the engines of Chrome, Firefox and Safari. The first time, get them with:
#   cd browser-test && npm ci && npx playwright install --with-deps chromium firefox webkit
# To use fewer: IBRAMENU_BROWSERS=chromium ./test-browser.sh
set -euo pipefail
cd "$(dirname "$0")"

[ -x bin/ibramenu ] || { echo "FAIL  bin/ibramenu is missing. Run: make build"; exit 1; }
[ -d browser-test/node_modules ] || (cd browser-test && npm ci)

port="${IBRAMENU_BROWSER_TEST_PORT:-8097}"
log="$(mktemp)"
IBRAMENU_LISTEN="127.0.0.1:$port" IBRAMENU_HTTPS=off ./bin/ibramenu demo >"$log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; rm -f "$log"' EXIT

for _ in $(seq 1 100); do
    if curl -fs --noproxy 127.0.0.1 -o /dev/null "http://127.0.0.1:$port/api/v1/health"; then break; fi
    kill -0 "$pid" 2>/dev/null || { echo "FAIL  the demo did not start"; cat "$log"; exit 1; }
    sleep 0.2
done

if ! IBRAMENU_SITE="http://127.0.0.1:$port" node browser-test/run.mjs; then
    echo "--- what the demo logged ---"
    tail -n 40 "$log"
    exit 1
fi
