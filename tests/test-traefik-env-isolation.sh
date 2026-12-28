#!/bin/bash
# Regression test: the Cloudflare token saved by the Traefik installer must not
# reach any other app. Every installer that uses the shared builder is run in a
# throwaway copy of the repository, with system commands replaced by stubs, and
# the resolved Compose configuration is searched for the token.
#
# Needs bash and the Docker Compose plugin. It needs no root access or running
# Docker daemon, and writes only to a temporary folder.
set -euo pipefail

# shellcheck source=tests/lib/installer-sandbox.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib/installer-sandbox.sh"

token="leaked-cloudflare-token"
email="leaked-owner@example.test"

checked=0
failed=0
while IFS= read -r -d '' script; do
    name="$(basename "$script" .sh)"
    reset_appdata
    printf 'CF_DNS_API_TOKEN=%s\nDOMAIN=example.test\nEMAIL=%s\n' \
        "$token" "$email" >"$appdata/.traefik.env"
    checked=$((checked + 1))

    if [ "$name" = "Traefik" ]; then
        # Traefik is the one app that needs the token.
        if ! config="$(resolved_config "$script" "example.test\n$email\n$token\n")"; then
            echo "FAIL  $name: no valid Compose configuration"
            failed=$((failed + 1))
        elif ! grep -q "CF_DNS_API_TOKEN: $token" <<<"$config"; then
            echo "FAIL  $name: did not receive its Cloudflare token"
            failed=$((failed + 1))
        else
            echo "ok    $name (receives the token)"
        fi
        continue
    fi

    if ! config="$(resolved_config "$script" 'test\ntest\ntest\n')"; then
        echo "FAIL  $name: no valid Compose configuration"
        failed=$((failed + 1))
    elif grep -qE "$token|$email" <<<"$config"; then
        echo "FAIL  $name: receives Traefik's private settings"
        failed=$((failed + 1))
    else
        echo "ok    $name"
    fi
done < <(builder_installers)

if [ "$checked" -eq 0 ]; then
    echo "FAIL  no installers were found"
    exit 1
fi
echo "$checked installers checked, $failed failed"
[ "$failed" -eq 0 ]
