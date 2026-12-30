#!/bin/sh
# Installs IBRAMENU 3.0 on a Linux machine without Docker, updates it, or
# removes it. Run it as root:
#
#   sh install.sh                    install the newest release, or update to it
#   sh install.sh --version VERSION  install that release, such as 3.0.0-preview.2
#   sh install.sh --from FOLDER      install the package that was unpacked in FOLDER,
#                                    or built there with "make build" (no download)
#   sh install.sh --uninstall        remove IBRAMENU and keep its data
#   sh install.sh --uninstall --delete-data
#                                    remove IBRAMENU, its data and its user
#
# It downloads the package for this machine's processor from the project's
# releases on GitHub, checks it against the list of checksums published
# beside it, and puts in place:
#
#   /usr/local/bin/ibramenu                  the program
#   /usr/local/lib/ibramenu/agents/          the agents that Linux servers download from it
#   /usr/local/lib/ibramenu/install.sh       this script, for updating and removing later
#   /etc/systemd/system/ibramenu.service     the service
#   /var/lib/ibramenu/                       its data, made by the service at the first start
#
# The service runs as the user "ibramenu", which has no rights and can't sign
# in. Running the script again updates the program and keeps the data and
# your own settings (systemctl edit ibramenu). It needs systemd, and curl or
# wget. The guide is at
# https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/install.md
set -eu

repository="ibracorp/ibramenu"
# Where the releases are listed and downloaded. Only tests set these.
api="${IBRAMENU_RELEASES_API:-https://api.github.com/repos/$repository/releases?per_page=30}"
downloads="${IBRAMENU_DOWNLOADS:-https://github.com/$repository/releases/download}"
# A folder that stands in for "/", for tests of this script.
root="${IBRAMENU_INSTALL_ROOT:-}"

program="$root/usr/local/bin/ibramenu"
library="$root/usr/local/lib/ibramenu"
unit="$root/etc/systemd/system/ibramenu.service"
data="$root/var/lib/ibramenu"

say() { printf '%s\n' "$*"; }
stop() { printf 'IBRAMENU was not changed: %s\n' "$*" >&2; exit 1; }

usage() {
    cat <<'END'
Installs IBRAMENU 3.0 on a Linux machine without Docker, updates it, or removes it. Run it as root:

  sh install.sh                    install the newest release, or update to it
  sh install.sh --version VERSION  install that release, such as 3.0.0-preview.2
  sh install.sh --from FOLDER      install the package that was unpacked in FOLDER,
                                   or built there with "make build" (no download)
  sh install.sh --uninstall        remove IBRAMENU and keep its data
  sh install.sh --uninstall --delete-data
                                   remove IBRAMENU, its data and its user
END
}

action=install
version=""
from=""
delete_data=no
while [ $# -gt 0 ]; do
    case "$1" in
    --version)
        [ $# -ge 2 ] || stop "--version needs a version, such as 3.0.0-preview.2"
        version="${2#v}"
        shift
        ;;
    --from)
        [ $# -ge 2 ] || stop "--from needs the folder that holds the package"
        from="$2"
        shift
        ;;
    --uninstall) action=uninstall ;;
    --delete-data) delete_data=yes ;;
    -h | --help)
        usage
        exit 0
        ;;
    *) stop "unknown option $1. Run it with --help to see the options." ;;
    esac
    shift
done
[ "$delete_data" = no ] || [ "$action" = uninstall ] || stop "--delete-data only goes with --uninstall"
[ -z "$from" ] || [ -z "$version" ] || stop "--from and --version don't go together: the folder already holds one version"

[ "$(id -u)" = 0 ] || stop "run it as root, for example with sudo"
[ "$(uname -s)" = Linux ] || stop "this installs on Linux only. On other systems, use Docker."
command -v systemctl >/dev/null 2>&1 && [ -d "$root/run/systemd/system" ] ||
    stop "this machine doesn't use systemd. Use Docker instead, or run the program from the package by hand."

running() { systemctl is-active --quiet ibramenu 2>/dev/null; }

if [ "$action" = uninstall ]; then
    if [ ! -e "$unit" ] && [ ! -e "$program" ] && [ ! -d "$library" ]; then
        if [ "$delete_data" = no ] || [ ! -d "$data" ]; then
            say "IBRAMENU is not installed here."
            exit 0
        fi
    fi
    systemctl disable --now ibramenu >/dev/null 2>&1 || true
    rm -f "$unit" "$program"
    rm -rf "$library"
    if [ "$delete_data" = yes ]; then
        # Your own settings for the service (systemctl edit ibramenu) go with the data.
        rm -rf "$data" "$unit.d"
        if id ibramenu >/dev/null 2>&1; then
            userdel ibramenu >/dev/null 2>&1 || true
        fi
    fi
    systemctl daemon-reload
    if [ "$delete_data" = yes ]; then
        say "IBRAMENU, its data and its user are removed."
    else
        say "IBRAMENU is removed. Its data is kept in /var/lib/ibramenu, so installing again carries on where you were."
        say "To delete the data as well, with your account, connections and history: rm -rf /var/lib/ibramenu && userdel ibramenu"
    fi
    say "Its accounts on your Proxmox servers and the agents on your Linux servers are still there. The guide says how to remove them."
    exit 0
fi

case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) stop "there is no package for this kind of processor ($(uname -m)). IBRAMENU is built for Intel/AMD (64-bit) and ARM (64-bit)." ;;
esac

work=""
cleanup() { [ -z "$work" ] || rm -rf "$work"; }
trap cleanup EXIT
trap 'exit 1' INT TERM

# fetch ADDRESS FILE downloads over HTTPS with whichever tool is here.
fetch() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL --retry 2 -o "$2" "$1"
    elif command -v wget >/dev/null 2>&1; then
        wget -q -O "$2" "$1"
    else
        stop "it needs curl or wget to download. Install one, for example with: apt install curl"
    fi
}

# A version that IBRAMENU 3 or later is released under: 3.0.1 or 3.0.1-preview.2.
is_version() {
    printf '%s\n' "$1" | grep -Eq '^([3-9]|[1-9][0-9]+)\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$'
}

if [ -z "$from" ]; then
    work="$(mktemp -d)"
    newest=no
    if [ -z "$version" ]; then
        newest=yes
        say "Looking for the newest release of IBRAMENU 3..."
        fetch "$api" "$work/releases" || stop "couldn't read the list of releases from GitHub. Check the internet connection of this machine, or name a version with --version."
        # The newest comes first in the list. The repository also holds the
        # releases of IBRAMENU 2, which are a different program. A full
        # release is preferred, and until there is one, the newest preview.
        tags="$(tr ',' '\n' <"$work/releases" | sed -n 's/.*"tag_name" *: *"v\([^"]*\)".*/\1/p')"
        for wanted in full preview; do
            for tag in $tags; do
                is_version "$tag" || continue
                case "$wanted:$tag" in full:*-*) continue ;; esac
                version="$tag"
                break 2
            done
        done
        [ -n "$version" ] || stop "found no release of IBRAMENU 3 on GitHub. Name a version with --version."
    fi
    is_version "$version" || stop "\"$version\" is not a version of IBRAMENU 3, such as 3.0.0-preview.2"
    if [ "$newest" = yes ] && [ -x "$program" ] && [ "$("$program" version 2>/dev/null)" = "$version" ] && running; then
        say "IBRAMENU $version is installed and running, and it is the newest release. Nothing to do."
        exit 0
    fi
    package="ibramenu-$version-linux-$arch"
    say "Downloading IBRAMENU $version for $arch..."
    fetch "$downloads/v$version/$package.tar.gz" "$work/$package.tar.gz" ||
        stop "couldn't download $package.tar.gz. Check the version: 3.0.0-preview.1 has no package for installing without Docker."
    fetch "$downloads/v$version/SHA256SUMS" "$work/SHA256SUMS" || stop "couldn't download the list of checksums for $version"
    # Only the line for this package counts, and it must be there.
    grep " $package.tar.gz\$" "$work/SHA256SUMS" >"$work/sum" && [ "$(wc -l <"$work/sum")" -eq 1 ] ||
        stop "the list of checksums doesn't name $package.tar.gz"
    (cd "$work" && sha256sum -c sum >/dev/null 2>&1) ||
        stop "the download doesn't match its checksum, so it is damaged or not what was published. Try again, and report it if it happens twice."
    tar -xzf "$work/$package.tar.gz" -C "$work" --no-same-owner
    from="$work/$package"
    [ -f "$from/install.sh" ] || stop "the package doesn't look as expected"
    # The package brings the installer that belongs to its version.
    IBRAMENU_INSTALL_ROOT="$root" sh "$from/install.sh" --from "$from"
    exit $?
fi

# From here on: put the package in FOLDER in place.
[ -d "$from" ] || stop "$from is not a folder"
from="$(cd "$from" && pwd)"
agents="$from/agents"
if [ ! -x "$from/ibramenu" ] && [ -x "$from/bin/ibramenu" ]; then
    # The folder of the code, after "make build".
    agents="$from/bin/agents"
    service="$from/packaging/ibramenu.service"
    from="$from/bin"
else
    service="$from/ibramenu.service"
fi
[ -x "$from/ibramenu" ] || stop "$from holds no program named ibramenu. Unpack a package there, or run \"make build\" in the folder of the code."
[ -f "$service" ] || stop "the service file is missing from the package"
ls "$agents"/ibramenu-agent-linux-* >/dev/null 2>&1 || stop "the agents for Linux servers are missing from the package"
new="$("$from/ibramenu" version 2>/dev/null)" || stop "the program in the package doesn't run on this machine. Is it the package for this kind of processor ($arch)?"

old=""
[ ! -x "$program" ] || old="$("$program" version 2>/dev/null || true)"
if [ -n "$old" ]; then
    say "Updating IBRAMENU from $old to $new..."
else
    say "Installing IBRAMENU $new..."
fi

if ! id ibramenu >/dev/null 2>&1; then
    nologin="$(command -v nologin 2>/dev/null || echo /usr/sbin/nologin)"
    useradd --system --user-group --home-dir /var/lib/ibramenu --no-create-home --shell "$nologin" ibramenu
fi

# The new files are complete before they take the place of the old ones, so
# an update that is interrupted leaves a program that works.
mkdir -p "$(dirname "$program")" "$library" "$(dirname "$unit")"
rm -rf "$library/agents.new"
mkdir "$library/agents.new"
cp "$agents"/ibramenu-agent-linux-* "$library/agents.new/"
chmod 755 "$library/agents.new" "$library/agents.new"/*
chmod 644 "$library/agents.new"/*.sig 2>/dev/null || true
cp "$from/ibramenu" "$program.new"
chmod 755 "$program.new"
self="$0"
[ ! -f "$(dirname "$service")/install.sh" ] || self="$(dirname "$service")/install.sh"
if [ "$(cd "$(dirname "$self")" && pwd)/$(basename "$self")" != "$library/install.sh" ]; then
    cp "$self" "$library/install.sh.new"
    chmod 755 "$library/install.sh.new"
    mv "$library/install.sh.new" "$library/install.sh"
fi

was_running=no
if running; then
    was_running=yes
    systemctl stop ibramenu
fi
had_data=no
[ ! -e "$data/ibramenu.db" ] || had_data=yes
mv "$program.new" "$program"
rm -rf "$library/agents"
mv "$library/agents.new" "$library/agents"
cp "$service" "$unit.new"
chmod 644 "$unit.new"
mv "$unit.new" "$unit"
systemctl daemon-reload
systemctl enable ibramenu >/dev/null 2>&1
since="$(date '+%Y-%m-%d %H:%M:%S')"
systemctl start ibramenu || true

# Where the web interface listens, in case it was changed with "systemctl edit".
listen="$(systemctl show ibramenu --property=Environment 2>/dev/null | tr ' ' '\n' | sed -n 's/^Environment=//; s/^IBRAMENU_LISTEN=//p' | tail -n 1)"
# The service counts as started as soon as the program runs, so give it a
# moment to open its database and its ports, and see that it stays up.
started=no
for _ in 1 2 3 4 5 6 7 8 9 10; do
    sleep 1
    if ! running; then
        started=no
        continue
    fi
    started=yes
    if IBRAMENU_LISTEN="$listen" "$program" healthcheck >/dev/null 2>&1; then break; fi
done
if [ "$started" = no ]; then
    say ""
    say "IBRAMENU $new is in place, but the service did not start. Its last lines:"
    journalctl -u ibramenu -n 15 --no-pager 2>/dev/null || true
    say ""
    say "In a Proxmox container (LXC), the protections of the service need nesting: select the container"
    say "in Proxmox, open Options, Features, tick Nesting, restart the container and run this again."
    exit 1
fi

say ""
if [ -n "$old" ]; then
    say "IBRAMENU $new is running. Your data and settings are as they were."
    [ "$was_running" = yes ] || say "(It was stopped before the update, and is started now.)"
    say "Linux servers: their cards say when a newer agent is ready for them."
else
    say "IBRAMENU $new is running."
    say ""
    say "Open https://<address of this machine>:8090 in your browser. The first time, the browser warns"
    say "about the certificate that IBRAMENU made for itself: choose Advanced and continue."
    code="$(journalctl -u ibramenu --since "$since" --no-pager 2>/dev/null | sed -n 's/.*"setup code"=//p' | tail -n 1)"
    if [ -n "$code" ]; then
        say "Then enter this setup code, and choose a name and a password:"
        say ""
        say "    $code"
        say ""
    elif [ "$had_data" = no ]; then
        say "The setup code it asks for is in the log: journalctl -u ibramenu | grep 'setup code'"
    else
        say "The data of an earlier installation is still here, so sign in as before."
    fi
fi
say "Update later with:  sudo sh /usr/local/lib/ibramenu/install.sh"
say "Remove it with:     sudo sh /usr/local/lib/ibramenu/install.sh --uninstall"
