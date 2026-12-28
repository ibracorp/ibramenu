#!/bin/bash
# Shared by the tests. Copies the menu into a temporary folder, points its fixed
# paths there, and replaces system commands with stubs, so installers can be run
# without root access, a Docker daemon or any change to this machine.

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
sandbox="$(mktemp -d)"
trap 'rm -rf "$sandbox"' EXIT

real_docker="$(command -v docker)" || { echo "docker is required"; exit 1; }
"$real_docker" compose version >/dev/null

app_root="$sandbox/ibramenu"
appdata="$sandbox/appdata"
stubs="$sandbox/stubs"

mkdir -p "$app_root" "$stubs"
cp -R "$repo_root/ibrafunc.sh" "$repo_root/.profile" "$repo_root/version" \
    "$repo_root/MenuOptions" "$app_root/"
find "$app_root" -type f \( -name '*.sh' -o -name '.profile' \) -exec sed -i \
    -e "s|/opt/ibracorp/ibramenu|$app_root|g" \
    -e "s|/opt/appdata|$appdata|g" {} +

for name in apt apt-get curl docker lsb_release mdless mount sleep systemctl wget; do
    printf '#!/bin/bash\nexit 0\n' >"$stubs/$name"
done
# shellcheck disable=SC2016
printf '#!/bin/bash\n[ "$1" = cols ] && echo 80\nexit 0\n' >"$stubs/tput"
printf '#!/bin/bash\nexec "$@"\n' >"$stubs/sudo"
# Tests can set FAKE_CONTAINER=lxc to run an installer as if inside an LXC.
# shellcheck disable=SC2016
printf '#!/bin/bash\necho "${FAKE_CONTAINER:-none}"\n[ -n "${FAKE_CONTAINER:-}" ]\n' >"$stubs/systemd-detect-virt"
chmod +x "$stubs"/*

reset_appdata() {
    rm -rf "$appdata"
    mkdir -p "$appdata"
    printf 'PUID=1000\nPGID=1000\n' >"$appdata/.id.env"
    echo 'TZ=UTC' >"$appdata/.timezone.env"
    echo 'TP_THEME=plex' >"$appdata/.themepark.env"
    echo >"$appdata/.traefik.env"
}

# Runs one installer, answering its prompts with the given text, and prints the
# resolved Compose configuration. The installer's own output goes to install.log.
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

# Lists every installer that uses the shared app builder, separated by NUL.
builder_installers() {
    grep -rlZE '^app[[:space:]]*$' "$app_root/MenuOptions" --include='*.sh' | sort -z
}

# For live tests: some GitHub test machines use port 443 themselves, so publish
# apps on 8443 there instead. The apps still use 443 inside their containers.
avoid_port_443() {
    find "$app_root/MenuOptions" -name '*.sh' -exec sed -i -E \
        -e 's/^(porte[0-9]*)="443"/\1="8443"/' -e "s/^( +- ')443:443'/\18443:443'/" {} +
}

# For live tests, when an app does not start: shows what Docker said and which
# programs on this machine already use the given ports.
explain_failed_start() {
    local port
    grep -iE 'error|failed' "$sandbox/install.log" | tail -5 || true
    for port in "$@"; do
        sudo ss -Hltnp "sport = :$port" | sed "s/^/port $port in use: /" || true
    done
}
