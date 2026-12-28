#!/bin/bash
# Regression test: the Cloudflare token saved by the Traefik installer must not
# reach any other app. Every installer that uses the shared builder is run in a
# throwaway copy of the repository, with system commands replaced by stubs, and
# the resolved Compose configuration is searched for the token.
#
# Needs bash and the Docker Compose plugin. It needs no root access or running
# Docker daemon, and writes only to a temporary folder.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
sandbox="$(mktemp -d)"
trap 'rm -rf "$sandbox"' EXIT

real_docker="$(command -v docker)" || { echo "docker is required"; exit 1; }
"$real_docker" compose version >/dev/null

token="leaked-cloudflare-token"
email="leaked-owner@example.test"
app_root="$sandbox/ibramenu"
appdata="$sandbox/appdata"
stubs="$sandbox/stubs"

# Copy the scripts and point their fixed paths at the sandbox.
mkdir -p "$app_root" "$stubs"
cp -R "$repo_root/ibrafunc.sh" "$repo_root/.profile" "$repo_root/version" \
    "$repo_root/MenuOptions" "$app_root/"
find "$app_root" -type f \( -name '*.sh' -o -name '.profile' \) -exec sed -i \
    -e "s|/opt/ibracorp/ibramenu|$app_root|g" \
    -e "s|/opt/appdata|$appdata|g" {} +

for name in apt apt-get curl docker lsb_release mdless mount sleep systemctl tput wget; do
    printf '#!/bin/bash\nexit 0\n' >"$stubs/$name"
done
# shellcheck disable=SC2016
printf '#!/bin/bash\n[ "$1" = cols ] && echo 80\nexit 0\n' >"$stubs/tput"
printf '#!/bin/bash\nexec "$@"\n' >"$stubs/sudo"
chmod +x "$stubs"/*

reset_appdata() {
    rm -rf "$appdata"
    mkdir -p "$appdata"
    printf 'PUID=1000\nPGID=1000\n' >"$appdata/.id.env"
    echo 'TZ=UTC' >"$appdata/.timezone.env"
    echo 'TP_THEME=plex' >"$appdata/.themepark.env"
    printf 'CF_DNS_API_TOKEN=%s\nDOMAIN=example.test\nEMAIL=%s\n' \
        "$token" "$email" >"$appdata/.traefik.env"
}

# Runs one installer, answering its prompts with the given text, and prints the
# resolved Compose configuration.
resolved_config() {
    local script=$1 answers=$2 compose_file
    (cd "$(dirname "$script")" &&
        printf '%b' "$answers" |
        PATH="$stubs:$PATH" bash "$script" >"$sandbox/install.log" 2>&1) || true
    compose_file="$(find "$appdata" -name compose.yaml)"
    if [ -z "$compose_file" ]; then
        echo "No compose.yaml was created" >&2
        return 1
    fi
    "$real_docker" compose -f "$compose_file" config 2>"$sandbox/config.log" || {
        cat "$sandbox/config.log" >&2
        return 1
    }
}

checked=0
failed=0
while IFS= read -r -d '' script; do
    name="$(basename "$script" .sh)"
    reset_appdata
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
done < <(grep -rlZE '^app[[:space:]]*$' "$app_root/MenuOptions" --include='*.sh' | sort -z)

if [ "$checked" -eq 0 ]; then
    echo "FAIL  no installers were found"
    exit 1
fi
echo "$checked installers checked, $failed failed"
[ "$failed" -eq 0 ]
