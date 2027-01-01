#!/bin/bash
# Puts IBRAMENU 3 in a small container of its own on a Proxmox VE node.
# Run it in the node's shell, as root:
#
#   bash proxmox-install.sh              create the container and install IBRAMENU in it
#   bash proxmox-install.sh --update ID  update IBRAMENU in the container with that ID
#
# Options for installing (each has a default, shown before anything is created):
#   --id ID           the container's ID          (default: the next free one)
#   --storage NAME    where its disk goes         (default: the first storage that holds containers)
#   --template-storage NAME  where the Debian template is kept  (default: a storage that has it
#                     already, then "local", then the first storage that holds templates)
#   --bridge NAME     the network it joins        (default: vmbr0)
#   --address CIDR --gateway ADDRESS              (default: DHCP), such as 192.168.1.50/24 and 192.168.1.1
#   --hostname NAME                               (default: ibramenu)
# Options for both:
#   --version VERSION the release to install      (default: the newest), such as 3.0.0-preview.2
#   --package FILE    a package you downloaded yourself, for a node without internet. It isn't checked.
#   --yes             don't ask before starting
#   --keep            if the install fails, keep the new container to look at
#
# What it does, in this order. It stops at the first thing that fails.
#   1. Shows what it is about to create and asks. Nothing is changed before you say yes.
#   2. Downloads the IBRAMENU package from the project's releases on GitHub and checks it
#      against the checksums published beside it.
#   3. Downloads Proxmox's own Debian 13 template, if the node doesn't have it (pveam checks it).
#   4. Creates an unprivileged container: 1 core, 512 MB memory, 4 GB disk, starts at boot.
#   5. Copies the package in and runs its installer (packaging/install.sh) there.
#
# It never changes a guest that exists: the ID must be free, and if a step fails it removes
# only the container that this run created, which it recognises by a mark in the notes.
# Remove IBRAMENU later with:  pct stop ID && pct destroy ID
# The guide: https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/install.md#on-proxmox-with-one-command
set -euo pipefail

repository="ibracorp/ibramenu"
# Where the releases are listed and downloaded. Only tests set these.
api="${IBRAMENU_RELEASES_API:-https://api.github.com/repos/$repository/releases?per_page=30}"
downloads="${IBRAMENU_DOWNLOADS:-https://github.com/$repository/releases/download}"

say() { printf '%s\n' "$*"; }
stop() { printf '\nStopped: %s\n' "$*" >&2; exit 1; }

id="" storage="" bridge=vmbr0 address="" gateway="" hostname=ibramenu
version="" package="" yes=no keep=no update="" templates=""
while [ $# -gt 0 ]; do
    case "$1" in
    --yes) yes=yes ;;
    --keep) keep=yes ;;
    -h | --help) sed -n '2,/^set -euo/p' "$0" | sed '$d; s/^# \{0,1\}//'; exit 0 ;;
    --template-storage)
        [ $# -ge 2 ] || stop "$1 needs a value. Run it with --help to see the options."
        templates="$2"
        shift
        ;;
    --id | --storage | --bridge | --address | --gateway | --hostname | --version | --package | --update)
        [ $# -ge 2 ] || stop "$1 needs a value. Run it with --help to see the options."
        declare "${1#--}=$2"
        shift
        ;;
    *) stop "unknown option $1. Run it with --help to see the options." ;;
    esac
    shift
done
version="${version#v}"

[ "$(id -u)" = 0 ] || stop "run it as root, in the shell of a Proxmox VE node."
for tool in pct pvesh pvesm pveam pveversion; do
    command -v "$tool" >/dev/null 2>&1 ||
        stop "this isn't a Proxmox VE node ($tool is missing). On another Linux machine, use packaging/install.sh."
done
[ "$(uname -m)" = x86_64 ] || stop "this needs a 64-bit Intel or AMD node."
pve="$(pveversion | sed -n 's|^pve-manager/\([0-9]*\)\..*|\1|p')"
[ "${pve:-0}" -ge 8 ] || stop "this needs Proxmox VE 8 or newer. It is made for Proxmox VE 9."
number='^[1-9][0-9]{2,8}$'
[ -z "$package" ] || [ -f "$package" ] || stop "$package is not a file."
[ -z "$package" ] || [ -z "$version" ] || stop "--package and --version don't go together: the file already holds one version."

work="$(mktemp -d)"
mark="" # set once this run is about to create a container
cleanup() {
    status=$?
    rm -rf "$work"
    [ "$status" != 0 ] && [ -n "$mark" ] || return 0
    # Only a container that carries this run's mark in its notes is removed.
    pct config "$id" 2>/dev/null | grep -q "$mark" || return 0
    if [ "$keep" = yes ]; then
        say "Container $id is kept. Look inside with: pct enter $id    Remove it with: pct stop $id; pct destroy $id"
        return 0
    fi
    say "Removing container $id, which this run created..."
    pct stop "$id" >/dev/null 2>&1 || true
    pct destroy "$id" --purge >/dev/null 2>&1 && say "Container $id is removed. Nothing else was changed." ||
        say "Couldn't remove container $id. Remove it with: pct stop $id; pct destroy $id"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

fetch() { # fetch ADDRESS FILE
    if command -v curl >/dev/null 2>&1; then curl -fsSL --retry 2 -o "$2" "$1"; else wget -q -O "$2" "$1"; fi
}
is_version() { [[ "$1" =~ ^([3-9]|[1-9][0-9]+)\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$ ]]; }

# Finds the newest release of IBRAMENU 3: a full release, or until there is one, the newest preview.
newest_version() {
    fetch "$api" "$work/releases" ||
        stop "couldn't read the list of releases from GitHub. Check the node's internet connection, or name a version with --version."
    local tags tag
    tags="$(tr ',' '\n' <"$work/releases" | sed -n 's/.*"tag_name" *: *"v\([^"]*\)".*/\1/p')"
    for tag in $tags; do if is_version "$tag" && [[ "$tag" != *-* ]]; then version="$tag"; return; fi; done
    for tag in $tags; do if is_version "$tag"; then version="$tag"; return; fi; done
    stop "found no release of IBRAMENU 3 on GitHub. Name a version with --version."
}

# Downloads the package of $version to $package and checks it against the published checksum.
download_package() {
    local name="ibramenu-$version-linux-amd64.tar.gz"
    say "Downloading IBRAMENU $version..."
    fetch "$downloads/v$version/$name" "$work/$name" ||
        stop "couldn't download $name. Releases have a package from 3.0.0-preview.2 on: 3.0.0-preview.1 has none."
    fetch "$downloads/v$version/SHA256SUMS" "$work/SHA256SUMS" || stop "couldn't download the checksums of $version."
    grep " $name\$" "$work/SHA256SUMS" >"$work/sum" && [ "$(wc -l <"$work/sum")" -eq 1 ] ||
        stop "the list of checksums doesn't name $name."
    (cd "$work" && sha256sum -c sum >/dev/null 2>&1) ||
        stop "the download doesn't match its checksum, so it is damaged or not what was published. Try again, and report it if it happens twice."
    say "The package matches its published checksum."
    package="$work/$name"
}

# Copies $package into container $id and runs the installer that is inside the package.
install_inside() {
    pct push "$id" "$package" /root/ibramenu-package.tar.gz
    # shellcheck disable=SC2016 # $result belongs to the shell in the container
    pct exec "$id" -- sh -c 'cd /root && rm -rf ibramenu-package && mkdir ibramenu-package &&
        tar -xzf ibramenu-package.tar.gz -C ibramenu-package --strip-components 1 --no-same-owner &&
        sh ibramenu-package/install.sh --from ibramenu-package; result=$?
        rm -rf ibramenu-package ibramenu-package.tar.gz; exit $result'
}

confirm() { # confirm QUESTION
    [ "$yes" = no ] || return 0
    [ -r /dev/tty ] || stop "there is no terminal to ask on. Run it in the node's shell, or add --yes."
    local answer
    read -r -p "$1 [y/N] " answer </dev/tty || answer=""
    [[ "$answer" =~ ^[Yy]([Ee][Ss])?$ ]] || { say "Nothing was changed."; exit 0; }
}

if [ -z "$package" ]; then
    [ -n "$version" ] || newest_version
    is_version "$version" || stop "\"$version\" is not a version of IBRAMENU 3, such as 3.0.0-preview.2."
    what="version $version, from github.com/$repository/releases, checked against its checksum"
else
    what="$package (your own file, not checked)"
fi

if [ -n "$update" ]; then
    id="$update"
    [[ "$id" =~ $number ]] || stop "\"$id\" is not a container ID."
    pct status "$id" 2>/dev/null | grep -q running || stop "container $id isn't running on this node. Start it first: pct start $id"
    pct exec "$id" -- test -f /usr/local/lib/ibramenu/install.sh ||
        stop "container $id doesn't hold an IBRAMENU that was installed this way."
    say "This updates IBRAMENU in container $id to $what."
    say "Your data and settings stay. IBRAMENU restarts, which takes a few seconds."
    confirm "Update it now?"
    [ -n "$package" ] || download_package
    install_inside
    exit 0
fi

# Everything below is read-only until the question.
if [ -n "$id" ]; then
    [[ "$id" =~ $number ]] || stop "\"$id\" is not an ID. Use a number from 100 up."
    pvesh get /cluster/nextid --vmid "$id" >/dev/null 2>&1 || stop "the ID $id is in use. Leave --id out to take the next free one."
else
    id="$(pvesh get /cluster/nextid)"
    [[ "$id" =~ $number ]] || stop "couldn't get a free ID from Proxmox."
fi
# first_storage CONTENT prints the first active storage that holds that kind of content.
first_storage() { pvesm status --content "$1" 2>/dev/null | awk 'NR > 1 && $3 == "active" { print $1; exit }'; }
if [ -n "$storage" ]; then
    pvesm status --content rootdir 2>/dev/null | awk -v name="$storage" 'NR > 1 && $1 == name && $3 == "active" { found = 1 } END { exit !found }' ||
        stop "the storage \"$storage\" isn't active or doesn't hold containers. See them with: pvesm status --content rootdir"
else
    storage="$(first_storage rootdir)"
    [ -n "$storage" ] || stop "found no storage that holds containers. See your storages with: pvesm status"
fi
# newest_template STORAGE prints the newest Debian 13 template that the storage holds.
newest_template() { pveam list "$1" 2>/dev/null | awk '{ print $1 }' | grep -E '/debian-13-standard_[^/]*_amd64\.tar\.' | sort -V | tail -n 1 || true; }
template_storages="$(pvesm status --content vztmpl 2>/dev/null | awk 'NR > 1 && $3 == "active" { print $1 }')"
[ -n "$template_storages" ] || stop "found no storage that holds container templates. Allow \"Container template\" on one under Datacenter, Storage."
template=""
if [ -n "$templates" ]; then
    printf '%s\n' "$template_storages" | grep -qxF "$templates" ||
        stop "the storage \"$templates\" isn't active or doesn't hold container templates. See them with: pvesm status --content vztmpl"
    template="$(newest_template "$templates")"
else
    # A storage that has the template already saves the download. Otherwise the node's own
    # "local" comes before a network share, which the first name on the list can be.
    for name in $template_storages; do
        template="$(newest_template "$name")"
        [ -z "$template" ] || { templates="$name"; break; }
    done
    if [ -z "$templates" ]; then
        templates="$(printf '%s\n' "$template_storages" | grep -xF local || printf '%s\n' "$template_storages" | head -n 1)"
    fi
fi
ip link show "$bridge" >/dev/null 2>&1 || stop "there is no network named $bridge on this node. Name yours with --bridge."
[[ "$hostname" =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]] || stop "\"$hostname\" can't be a hostname. Use lowercase letters, digits and hyphens."
network="name=eth0,bridge=$bridge,ip=dhcp"
if [ -n "$address" ] || [ -n "$gateway" ]; then
    [[ "$address" =~ ^[0-9.]+/[0-9]+$ ]] || stop "--address needs an address with its prefix, such as 192.168.1.50/24."
    [[ "$gateway" =~ ^[0-9.]+$ ]] || stop "--address needs --gateway too, such as 192.168.1.1."
    network="name=eth0,bridge=$bridge,ip=$address,gw=$gateway"
fi

say "This creates one new container on this node and installs IBRAMENU in it:"
say ""
say "  ID and name    $id, $hostname"
say "  Size           1 core, 512 MB memory, 4 GB disk on \"$storage\""
say "  Network        $bridge, ${address:-address from DHCP}${gateway:+, gateway $gateway}"
say "  System         Debian 13, ${template:-downloaded from Proxmox to \"$templates\" (about 130 MB) and kept there}"
say "  IBRAMENU       $what"
say "  Also           unprivileged, with nesting, starts when the node starts, no root password"
say ""
say "No other guest is changed. If a step fails, the new container is removed again."
[ "$pve" -ge 9 ] || say "Note: this is made for Proxmox VE 9 and hasn't been tried on version $pve."
confirm "Create it now?"

[ -n "$package" ] || download_package
if [ -z "$template" ]; then
    say "Downloading the Debian 13 template..."
    pveam update >/dev/null || stop "couldn't refresh Proxmox's list of templates. Check the node's internet connection."
    file="$(pveam available --section system | awk '{ print $2 }' | grep -E '^debian-13-standard_.*_amd64\.tar\.' | sort -V | tail -n 1 || true)"
    [ -n "$file" ] || stop "Proxmox's list has no Debian 13 template."
    pveam download "$templates" "$file" >/dev/null || stop "couldn't download $file."
    template="$templates:vztmpl/$file"
fi

say "Creating container $id..."
mark="ibramenu-install-$(date +%s)-$$"
pct create "$id" "$template" --hostname "$hostname" --cores 1 --memory 512 --rootfs "$storage:4" \
    --net0 "$network" --unprivileged 1 --features nesting=1 --onboot 1 --tags ibramenu \
    --description "IBRAMENU 3, installed by proxmox-install.sh ($mark)" >/dev/null
pct start "$id"
say "Waiting for it to start..."
found=""
for _ in $(seq 30); do
    if pct exec "$id" -- test -d /run/systemd/system 2>/dev/null; then
        found="$(pct exec "$id" -- hostname -I 2>/dev/null | awk '{ print $1 }' || true)"
        [ -z "$found" ] || break
    fi
    sleep 2
done
pct exec "$id" -- test -d /run/systemd/system || stop "the container didn't finish starting."
install_inside

say ""
say "IBRAMENU runs in container $id. Open https://${found:-<address of container $id>}:8090 and enter the setup code above."
[ -n "$found" ] || say "The container has no address yet. Find it later under its Network tab, or run again with --address and --gateway."
say "Update later, on this node:   bash $(basename "$0") --update $id"
say "Remove it, with its data:     pct stop $id && pct destroy $id"
say "Get a shell inside it:        pct enter $id"
