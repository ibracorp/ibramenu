#!/bin/bash
# Regression test: the step "Install Docker Compose" uses Docker's own package
# and no longer downloads Docker Compose 2.2.3 from January 2022. What earlier
# versions downloaded is removed, the menu says when it is still in the way,
# and a newer Compose that someone put in their home folder is left alone.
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

step="$app_root/MenuOptions/Submenu Basic Install Steps/Install Docker Compose/Install Docker Compose.sh"
server="$sandbox/server"
home="$server/home"
bin="$server/local-bin"
plugins="$server/system/usr/libexec/docker/cli-plugins"
old="$home/.docker/cli-plugins/docker-compose"

if grep -rnE 'compose/releases/download|docker/compose-cli' "$repo_root" --include='*.sh' --exclude-dir=tests; then
    fail "a script still downloads Docker Compose by itself"
fi

# Stands in for apt-get: installing the package puts the plugin in the system folder.
cat >"$stubs/apt-get" <<EOF
#!/bin/bash
echo "apt-get \$*" >>"$server/calls"
[ "\$1" = install ] || exit 0
[ -e "$server/no-packages" ] && exit 100
mkdir -p "$plugins" && cp "$stubs/docker" "$plugins/docker-compose"
EOF
printf '#!/bin/bash\necho "docker $*" >>"%s/calls"\n' "$server" >"$stubs/docker"

# Sets up a server the way version 2.5 left it, or with someone's own newer Compose.
prepare() {
    rm -rf "${server:?}"
    mkdir -p "$(dirname "$old")" "$bin"
    echo "$1" >"$old"
    printf 'program that starts com.docker.cli\n' >"$bin/docker"
    ln -s /usr/bin/docker "$bin/com.docker.cli"
}
run() {
    env PATH="$stubs:$PATH" HOME="$home" SUDO_USER= IBRAMENU_LOCAL_BIN="$bin" IBRAMENU_PLUGIN_ROOT="$server/system" \
        IBRAMENU_OLD_COMPOSE_SHA256="$(echo "compose 2.2.3" | sha256sum | cut -d' ' -f1)" "$@" 2>&1
}

# 1. A server set up by version 2.5.
prepare "compose 2.2.3"
run bash "$step" >"$sandbox/log" || fail "the step stops with an error"
grep -q 'apt-get install docker-compose-plugin' "$server/calls" || fail "the step does not install Docker's package"
[ ! -e "$old" ] || fail "the old Docker Compose is still in the home folder"
[ ! -e "$bin/docker" ] && [ ! -L "$bin/com.docker.cli" ] || fail "the retired program is still in front of docker"
grep -q 'docker compose version' "$server/calls" || fail "the step does not show the version in use"

# 2. Docker's package is already there: nothing is installed, the old one still goes.
prepare "compose 2.2.3"
mkdir -p "$plugins" && cp "$stubs/docker" "$plugins/docker-compose"
run bash "$step" >/dev/null
grep -q 'apt-get' "$server/calls" && fail "the step installs the package although it is there"
[ ! -e "$old" ] || fail "the old Docker Compose stays when the package is already installed"

# 3. Docker's package cannot be installed: say so and keep what works.
prepare "compose 2.2.3"
touch "$server/no-packages"
output="$(run bash "$step")" && fail "the step reports a success without Docker's package"
grep -q 'Run "Install Docker" first' <<<"$output" || fail "the step does not say what to do: $output"
[ -e "$old" ] && [ -e "$bin/docker" ] || fail "the step removes the old Compose although no other is installed"

# 4. Someone's own, newer Compose and their own docker command are not ours to remove.
prepare "compose 9.9.9"
echo "my own wrapper" >"$bin/docker"
run bash "$step" >/dev/null
[ -e "$old" ] || fail "a Compose that is not the old one was removed"
[ -e "$bin/docker" ] && [ -L "$bin/com.docker.cli" ] || fail "a docker command that is not the retired program was removed"

# 5. The menu says it once when the old one is in the way, and is quiet otherwise.
cp "$repo_root/ibramenu.sh" "$app_root/"
mkdir "$sandbox/motd" "$sandbox/menu"
sed -i -e "s|/opt/ibracorp/ibramenu|$app_root|g" -e "s|/opt/ibracorp/|$sandbox/|g" \
    -e "s|/etc/update-motd.d|$sandbox/motd|g" "$app_root/ibramenu.sh" "$app_root/ibrafunc.sh"
echo 'IBRADISCLAIMER=accepted' >"$sandbox/IBRADISCLAIMER"
reset_appdata
open_menu() {
    printf 'b\n\nb\n\nx\n' | run timeout 20 bash "$app_root/ibramenu.sh" "$sandbox/menu/" | grep -c 'old Docker Compose' || true
}
prepare "compose 2.2.3"
[ "$(open_menu)" = 1 ] || fail "the menu does not say, once, that the old Docker Compose is in the way"
prepare "compose 9.9.9"
rm "$bin/com.docker.cli"
[ "$(open_menu)" = 0 ] || fail "the menu warns although the old Docker Compose is not there"

[ "$failed" -eq 0 ] && echo "ok    Docker Compose comes from Docker's package, and the old download is removed"
exit "$failed"
