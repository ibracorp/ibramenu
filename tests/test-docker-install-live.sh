#!/bin/bash
# Installs Docker with the real installers in a clean container and checks that
# the commands work. Usage: test-docker-install-live.sh <image> <main|menu>
#
# "main" is the IBRAMENU installer. "menu" is the Install Docker menu option.
# Each run starts with the package entry that IBRAMENU 2.4 left behind.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
image=$1
installer=$2

docker run --rm -i -v "$repo_root:/source:ro" -e INSTALLER="$installer" -e DEBIAN_FRONTEND=noninteractive \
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
apt-get update 2>&1 | tee /tmp/update
if grep -qE '^(E|W):' /tmp/update; then
    echo "FAIL  apt update reports a problem"
    exit 1
fi
echo "ok    $PRETTY_NAME, $INSTALLER installer"
INSIDE
