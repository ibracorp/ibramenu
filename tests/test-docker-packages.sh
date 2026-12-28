#!/bin/bash
# Regression test: both Docker installers must use the packages made for the
# system they run on. Ubuntu's packages do not work on Debian.
#
# Runs the real scripts with system commands replaced. Changes nothing here.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# These replace the commands that would change the system.
mkdir "$work/bin"
for name in apt apt-get curl gem git gpg groupadd usermod; do
    printf '#!/bin/bash\necho "%s $*" >>"%s/calls"\n' "$name" "$work" >"$work/bin/$name"
done
# shellcheck disable=SC2016
printf '#!/bin/bash\nexec "$@"\n' >"$work/bin/sudo"
printf '#!/bin/bash\necho amd64\n' >"$work/bin/dpkg"
# shellcheck disable=SC2016
printf '#!/bin/bash\n. "%s/etc/os-release"; echo "$VERSION_CODENAME"\n' "$work" >"$work/bin/lsb_release"
chmod +x "$work/bin"/*

failed=0
check() {
    local system=$1 expected=$2 os_release=$3 name script entry
    for name in "ibrainstall.sh" "MenuOptions/Submenu Basic Install Steps/Install Docker/Install Docker.sh"; do
        rm -rf "${work:?}"/{etc,opt,usr,calls}
        mkdir -p "$work/etc/apt/sources.list.d" "$work/etc/apt/keyrings" "$work/usr/share/keyrings" "$work/opt/ibracorp/ibramenu"
        printf '%b' "$os_release" >"$work/etc/os-release"
        touch "$work/etc/apt/keyrings/docker.asc" "$work/opt/ibracorp/ibramenu/.profile" "$work/opt/ibracorp/ibramenu/keep"
        # Left behind by an earlier attempt with the wrong packages.
        echo "deb https://download.docker.com/linux/ubuntu wrong stable" >"$work/etc/apt/sources.list.d/docker.list"
        script="$work/script.sh"
        sed -E "s#(^|[^.a-z])/(etc|opt|usr/share)/#\1$work/\2/#g; s/command -v docker/command -v docker-looks-missing/" "$repo_root/$name" >"$script"
        echo ibranet | env PATH="$work/bin:$PATH" USER=test IBRAMENU_SKIP_ALIASES=1 IBRAMENU_SKIP_MOTD=1 \
            IBRAMENU_LAUNCHER_DIR="$work/launchers" bash "$script" >"$work/log" 2>&1 || true
        entry="$(cat "$work/etc/apt/sources.list.d"/* 2>/dev/null | tr '\n' ' ')"

        if [ "$expected" = none ]; then
            if [ -e "$work/calls" ] || [ ! -e "$work/opt/ibracorp/ibramenu/keep" ]; then
                echo "FAIL  $system, $name: changed the system although Docker does not support it"
                failed=1
                continue
            fi
        elif [[ "$entry" != *"linux/${expected% *} "*"${expected#* } "* || "$entry" == *wrong* ]] ||
            ! grep -q "linux/${expected% *}/gpg" "$work/calls" || ! grep -q 'install docker-ce' "$work/calls"; then
            echo "FAIL  $system, $name: expected $expected, got: $entry"
            failed=1
            continue
        fi
        echo "ok    $system, ${name##*/}: $expected"
    done
}

check "Ubuntu 22.04" "ubuntu jammy" 'ID=ubuntu\nID_LIKE=debian\nVERSION_CODENAME=jammy\nUBUNTU_CODENAME=jammy\n'
check "Ubuntu 24.04" "ubuntu noble" 'ID=ubuntu\nID_LIKE=debian\nVERSION_CODENAME=noble\nUBUNTU_CODENAME=noble\n'
check "Debian 12" "debian bookworm" 'ID=debian\nVERSION_CODENAME=bookworm\n'
check "Debian 13" "debian trixie" 'ID=debian\nVERSION_CODENAME=trixie\n'
check "Linux Mint 22" "ubuntu noble" 'ID=linuxmint\nID_LIKE="ubuntu debian"\nVERSION_CODENAME=wilma\nUBUNTU_CODENAME=noble\n'
check "Linux Mint Debian 6" "debian bookworm" 'ID=linuxmint\nID_LIKE=debian\nVERSION_CODENAME=faye\nDEBIAN_CODENAME=bookworm\n'
check "Fedora" none 'ID=fedora\nVERSION_CODENAME=""\n'

exit "$failed"
