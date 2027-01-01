#!/bin/bash
# Installs Docker with the real installers in a clean container and checks that
# the commands work. Usage: test-docker-install-live.sh <image> <main|menu>
#
# "main" is the IBRAMENU installer. "menu" is the Install Docker menu option,
# followed by Install Docker Compose: first the one of version 2.5, with its real
# downloads, then the current one, which has to put Docker's own Compose back.
# Each run starts with the package entry that IBRAMENU 2.4 left behind.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
image=$1
installer=$2

# The Compose step as version 2.5 published it
old="$(mktemp -d)"
trap 'rm -rf "$old"' EXIT
chmod 755 "$old"
old_step="2.5:MenuOptions/Submenu Basic Install Steps/Install Docker Compose/Install Docker Compose.sh"
if ! git -C "$repo_root" rev-parse -q --verify 'refs/tags/2.5^{commit}' >/dev/null; then
    git -C "$repo_root" fetch -q --depth 1 origin tag 2.5 2>/dev/null || true
fi
git -C "$repo_root" show "$old_step" >"$old/compose-step.sh" 2>/dev/null || rm -f "$old/compose-step.sh"

docker run --rm -i -v "$repo_root:/source:ro" -v "$old:/old:ro" -e INSTALLER="$installer" -e DEBIAN_FRONTEND=noninteractive \
    "$image" bash -euo pipefail <<'INSIDE'
. /etc/os-release
echo "deb https://download.docker.com/linux/ubuntu $VERSION_CODENAME stable" >/etc/apt/sources.list.d/docker.list
if [ "$INSTALLER" = main ]; then
    cp -r /source /tmp/source
    export IBRAMENU_CLONE_SOURCE=/tmp/source IBRAMENU_CLONE_BRANCH=test IBRAMENU_SKIP_MOTD=1 USER=root
    # The installer adds git itself, so give it a repository made from these files.
    mv /etc/apt/sources.list.d/docker.list /tmp/
    apt-get update -qq && apt-get install -y -qq git >/dev/null
    mv /tmp/docker.list /etc/apt/sources.list.d/
    rm -rf /tmp/source/.git
    git -C /tmp/source init -q -b test
    git -C /tmp/source add -A
    git -C /tmp/source -c user.name=test -c user.email=test@example.test commit -qm test
    bash /tmp/source/ibrainstall.sh </dev/null >/tmp/log 2>&1 || { tail -30 /tmp/log; exit 1; }
    test -x /opt/ibracorp/ibramenu/ibramenu.sh
else
    mv /etc/apt/sources.list.d/docker.list /tmp/
    apt-get update -qq && apt-get install -y -qq sudo >/dev/null
    mv /tmp/docker.list /etc/apt/sources.list.d/
    mkdir -p /opt/ibracorp/ibramenu
    cp /source/.profile /opt/ibracorp/ibramenu/
    # Creating the network needs a running Docker, which this container has not.
    echo ibranet | USER=root bash "/source/MenuOptions/Submenu Basic Install Steps/Install Docker/Install Docker.sh" >/tmp/log 2>&1 || true
fi
docker --version || { tail -30 /tmp/log; exit 1; }
docker compose version
if [ "$INSTALLER" = menu ]; then
    packaged="$(docker compose version --short)"
    if [ -f /old/compose-step.sh ]; then
        bash /old/compose-step.sh >/tmp/old-log 2>&1 || true
        if [ "$(docker compose version --short 2>/dev/null | tr -d v)" = 2.2.3 ]; then
            echo "      as version 2.5 left it: Docker Compose 2.2.3 is used in place of $packaged"
        else
            echo "note  the Compose step of version 2.5 did not put its old download in place here"
        fi
        if [ -e /usr/local/bin/com.docker.cli ]; then
            echo "      as version 2.5 left it: $(command -v docker) is in front of /usr/bin/docker"
        else
            echo "note  the Compose step of version 2.5 did not put its program in front of docker here"
            tail -n 4 /tmp/old-log | sed 's/^/      /'
        fi
    else
        echo "note  the tag 2.5 is not available here, so its Compose step was not run first"
    fi
    cp /source/ibrafunc.sh /source/version /opt/ibracorp/ibramenu/
    bash "/source/MenuOptions/Submenu Basic Install Steps/Install Docker Compose/Install Docker Compose.sh" >/tmp/log 2>&1 ||
        { tail -30 /tmp/log; echo "FAIL  Install Docker Compose stops with an error"; exit 1; }
    hash -r
    if [ "$(docker compose version --short)" != "$packaged" ]; then
        echo "FAIL  docker compose is $(docker compose version --short), not Docker's own $packaged"
        exit 1
    fi
    if [ -e /root/.docker/cli-plugins/docker-compose ] || [ -e /usr/local/bin/com.docker.cli ] ||
        [ "$(command -v docker)" != /usr/bin/docker ]; then
        echo "FAIL  what the Compose step of version 2.5 downloaded is still there"
        exit 1
    fi
    echo "ok    Install Docker Compose leaves Docker's own Compose $packaged in use"
fi
apt-get update 2>&1 | tee /tmp/update
if grep -qE '^(E|W):' /tmp/update; then
    echo "FAIL  apt update reports a problem"
    exit 1
fi
echo "ok    $PRETTY_NAME, $INSTALLER installer"
INSIDE
