#!/bin/sh
# Installs the IBRAMENU agent on this Linux server and adds the server to
# IBRAMENU. The web interface shows the command that runs this script, with
# the address of your IBRAMENU server, the fingerprint of its key, a
# single-use code and what this server allows.
#
# What it does, all of it on this server:
#   1. Downloads the agent from your IBRAMENU server, after checking the
#      server's key, to /usr/local/lib/ibramenu-agent
#   2. Creates the user ibramenu-agent, which has no rights and no password
#   3. Presents the code, and writes what this server allows to
#      /etc/ibramenu-agent/policy.json
#   4. Starts the service ibramenu-agent
#   5. Only with --with-docker: installs Docker Engine and its Compose plugin
#      from Docker's own package repository, download.docker.com
#
# With --only-docker it does step 5 alone, for a server that already has the
# agent.
#
# To undo all of it later: /usr/local/lib/ibramenu-agent/ibramenu-agent uninstall
set -eu

stop() {
    echo "ibramenu-agent: $1" >&2
    exit 1
}

# Installs Docker Engine and the Compose plugin the way Docker's own guide
# does for Debian and Ubuntu. It changes nothing if Docker is already there.
install_docker() {
    if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
        echo "Docker is already installed."
        return 0
    fi
    os="" codename=""
    if [ -r /etc/os-release ]; then
        os="$(. /etc/os-release && echo "${ID:-}")"
        codename="$(. /etc/os-release && echo "${VERSION_CODENAME:-}")"
    fi
    case "$os" in
    debian | ubuntu) ;;
    *)
        echo "ibramenu-agent: IBRAMENU only installs Docker on Debian and Ubuntu, and this is '${os:-unknown}'" >&2
        return 1
        ;;
    esac
    [ -n "$codename" ] || {
        echo "ibramenu-agent: /etc/os-release does not name this release, so Docker's packages for it cannot be found" >&2
        return 1
    }
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq &&
        apt-get install -y -qq ca-certificates curl &&
        install -m 0755 -d /etc/apt/keyrings &&
        curl -fsSL "https://download.docker.com/linux/$os/gpg" -o /etc/apt/keyrings/docker.asc &&
        chmod a+r /etc/apt/keyrings/docker.asc &&
        echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/$os $codename stable" >/etc/apt/sources.list.d/docker.list &&
        apt-get update -qq &&
        apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin &&
        systemctl enable --now docker &&
        docker compose version
}

main() {
    # Others may read what is made here, and only root may change it.
    umask 022
    # Two options are for this script alone. The agent never sees them.
    with_docker="" only_docker=""
    for value in "$@"; do
        shift
        case "$value" in
        --with-docker) with_docker=1 ;;
        --only-docker) only_docker=1 ;;
        *) set -- "$@" "$value" ;;
        esac
    done
    if [ -n "$only_docker" ]; then
        [ "$(id -u)" = 0 ] || stop "run this as root. This user is not root, and sudo is not installed or did not give root"
        install_docker || stop "Docker could not be installed. The lines above say why"
        echo "Docker is ready. IBRAMENU shows it within a minute."
        return 0
    fi

    server="" pin=""
    # The options are passed on as they are. Two of them are needed here too.
    previous=""
    for value in "$@"; do
        case "$previous" in
        --server) server="${value%/}" ;;
        --pin) pin="$value" ;;
        esac
        previous="$value"
    done
    [ -n "$server" ] && [ -n "$pin" ] || stop "use the whole command that IBRAMENU shows, with --server, --pin and --code"
    case "$server" in
    https://*) ;;
    *) stop "the server's address must start with https://" ;;
    esac

    [ "$(id -u)" = 0 ] || stop "run this as root. This user is not root, and sudo is not installed or did not give root"
    [ -d /run/systemd/system ] || stop "this server does not use systemd, which the agent needs"
    command -v curl >/dev/null || stop "curl is missing: install it first, for example with: apt-get install curl"
    command -v useradd >/dev/null || stop "useradd is missing"
    [ ! -e /var/lib/ibramenu-agent/server.json ] ||
        stop "this server already has an agent. To start again, first run: /usr/local/lib/ibramenu-agent/ibramenu-agent uninstall"

    case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) stop "there is no agent for this kind of processor: $(uname -m)" ;;
    esac

    os=""
    [ ! -r /etc/os-release ] || os="$(. /etc/os-release && echo "${ID:-}")"
    case "$os" in
    debian | ubuntu) ;;
    *) echo "ibramenu-agent: note: the agent is only tested on Debian and Ubuntu, and this is '${os:-unknown}'" >&2 ;;
    esac

    dir=/usr/local/lib/ibramenu-agent
    mkdir -p "$dir"
    chown root:root "$dir"
    chmod 755 "$dir"
    new="$dir/ibramenu-agent.download"
    # -k: the server's certificate is its own. --pinnedpubkey: only a server
    # that holds the key with this fingerprint is accepted.
    curl -fsSk --proto '=https' --pinnedpubkey "$pin" -o "$new" "$server/agent/v1/agent/$arch" ||
        stop "the agent could not be downloaded from $server"
    chmod 755 "$new"
    "$new" version >/dev/null || {
        rm -f "$new"
        stop "the downloaded agent does not run on this server"
    }
    mv -f "$new" "$dir/ibramenu-agent"

    id ibramenu-agent >/dev/null 2>&1 ||
        useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin ibramenu-agent

    "$dir/ibramenu-agent" enrol "$@"

    cat >/etc/systemd/system/ibramenu-agent.service <<'UNIT'
[Unit]
Description=IBRAMENU agent
Documentation=https://github.com/ibracorp/ibramenu/tree/v3/platform
After=network-online.target
Wants=network-online.target

[Service]
# Starts the root half, which starts the network half as the user
# ibramenu-agent. Options that need namespaces are left out, because they
# fail inside containers such as a Proxmox LXC.
ExecStart=/usr/local/lib/ibramenu-agent/ibramenu-agent run
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
    systemctl daemon-reload
    systemctl enable --now ibramenu-agent.service

    echo "The agent is running. This server appears in IBRAMENU within a minute."
    echo "To remove it again: $dir/ibramenu-agent uninstall"

    if [ -n "$with_docker" ]; then
        echo "Installing Docker..."
        install_docker ||
            stop "the agent is installed and running, but Docker could not be installed. The lines above say why. IBRAMENU shows a command to try again, on the Linux servers page under Docker"
        echo "Docker is ready for apps."
    fi
}

# The script only starts once all of it has arrived.
main "$@"
