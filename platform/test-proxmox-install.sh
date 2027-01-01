#!/bin/bash
# Tests packaging/proxmox-install.sh without a Proxmox node. Stand-ins for
# pct, pvesh, pvesm, pveam, pveversion, ip and id keep a pretend node in a
# folder and write down every call. Packages are served from this machine
# instead of GitHub. Inside the pretend container, the real commands of the
# script run against a pretend package. Needs bash, curl and python3 only.
set -u
cd "$(dirname "${BASH_SOURCE[0]}")"
export NO_PROXY=127.0.0.1 no_proxy=127.0.0.1
script="$PWD/packaging/proxmox-install.sh"
work="$(mktemp -d)"
served_pid=""
trap '[ -z "$served_pid" ] || kill "$served_pid" 2>/dev/null; rm -rf "$work"' EXIT
checks=0
fails=0
pass() { checks=$((checks + 1)); echo "  ok    $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; sed 's/^/        /' "$work/out"; }
# said TEXT WHAT: the last run printed TEXT.   called / not_called PATTERN WHAT: look in the list of calls.
said() { if grep -qF -- "$1" "$work/out"; then pass "$2"; else fail "$2"; fi; }
called() { if grep -qE -- "$1" "$node/calls"; then pass "$2"; else fail "$2"; fi; }
not_called() { if grep -qE -- "$1" "$node/calls"; then fail "$2"; else pass "$2"; fi; }

# The stand-ins: one script, called by the name of each tool.
mkdir "$work/bin"
cat >"$work/bin/tool" <<'TOOL'
#!/bin/bash
tool="$(basename "$0")"
echo "$tool $*" >>"$NODE/calls"
guest="$NODE/guests/${2:-}"
case "$tool $1" in
"id -u") echo 0 ;;
"sleep "*) ;; # the script's waits take no time here
"pveversion "*) echo "pve-manager/${PVE:-9.1.4}/0123abcd (running kernel: 6.17.2-1-pve)" ;;
"ip link") [ "$3" = vmbr0 ] ;;
"pvesh get") if [ "${3:-}" = --vmid ]; then [ ! -e "$NODE/guests/$4" ]; else echo 105; fi ;;
"pvesm status")
    echo "Name Type Status Total Used Available %"
    echo "offline nfs inactive 0 0 0 0%"
    # A network share comes before "local" by name, as on the first real node that ran this.
    [ "$3" = vztmpl ] && printf 'backupbox cifs active 100 10 90 10%%\nlocal dir active 100 10 90 10%%\n' || echo "local-lvm lvmthin active 100 10 90 10%"
    ;;
"pveam list") grep "^$2:" "$NODE/templates" 2>/dev/null || true ;;
"pveam update") ;;
"pveam available") printf 'system debian-12-standard_12.12-1_amd64.tar.zst\nsystem debian-13-standard_13.1-2_amd64.tar.zst\n' ;;
"pveam download") echo "$2:vztmpl/$3 120MB" >>"$NODE/templates" ;;
"pct create")
    [ ! -e "$guest" ] || { echo "CT $2 already exists" >&2; exit 1; }
    mkdir -p "$guest/root"
    echo "$*" >"$guest/config"
    [ "${BREAK:-}" != create ] || exit 1
    ;;
"pct config") cat "$guest/config" 2>/dev/null ;;
"pct start") [ "${BREAK:-}" != start ] && echo running >"$guest/status" ;;
"pct status") echo "status: $(cat "$guest/status" 2>/dev/null || echo stopped)" ;;
"pct stop") echo stopped >"$guest/status" ;;
"pct destroy") rm -rf "$guest" ;;
"pct push") cp "$3" "$guest$4" ;;
"pct exec")
    shift 3
    case "$*" in
    "test -d /run/systemd/system") exit 0 ;;
    "hostname -I") echo "${ADDRESS-192.0.2.10 fd00::10}" ;;
    "test -f /usr/local/lib/ibramenu/install.sh") [ -f "$guest/installed" ] ;;
    "sh -c "*) GUEST="$guest" sh -c "${3//\/root/$guest/root}" ;;
    *) echo "the stand-in for pct exec doesn't know: $*" >&2; exit 1 ;;
    esac
    ;;
*) echo "the stand-in doesn't know: $tool $*" >&2; exit 1 ;;
esac
TOOL
chmod +x "$work/bin/tool"
for tool in id sleep pveversion ip pvesh pvesm pveam pct; do ln -s tool "$work/bin/$tool"; done

# Pretend packages. Their installer writes down what it was given, and fails for version 3.0.9.
package() { # package VERSION
    local name="ibramenu-$1-linux-amd64"
    mkdir -p "$work/served/v$1" "$work/build/$name"
    cat >"$work/build/$name/install.sh" <<END
[ "\$1 \$2" = "--from ibramenu-package" ] && [ -f "\$2/install.sh" ] || exit 2
[ "$1" != 3.0.9 ] || { echo "the service did not start"; exit 1; }
echo "$1" >"\$GUEST/installed"
echo "IBRAMENU $1 is running. Setup code ABCD-1234"
END
    tar -C "$work/build" -czf "$work/served/v$1/$name.tar.gz" "$name"
    (cd "$work/served/v$1" && sha256sum "$name.tar.gz" >SHA256SUMS)
}
package 3.0.0-preview.2
package 3.0.0-preview.3
package 3.0.9
package 3.0.8
echo "something else" >"$work/served/v3.0.8/ibramenu-3.0.8-linux-amd64.tar.gz"
releases() { printf '[' >"$work/served/releases"; for tag in "$@"; do printf '{"tag_name": "%s", "body": "x"},' "$tag" >>"$work/served/releases"; done; echo '{}]' >>"$work/served/releases"; }
(cd "$work/served" && exec python3 -m http.server 18092 --bind 127.0.0.1 >/dev/null 2>&1) &
served_pid=$!
for _ in $(seq 50); do curl -sf http://127.0.0.1:18092/ >/dev/null && break; /bin/sleep 0.1; done

# fresh starts a new pretend node, with a VM 100 and a container 104 that must never be touched.
fresh() {
    node="$work/node$checks"
    mkdir -p "$node/guests/100" "$node/guests/104/root"
    echo "someone's guest" >"$node/guests/104/config"
    echo running >"$node/guests/104/status"
    : >"$node/calls"
    releases v3.0.0-preview.3 2.5 v3.0.0-preview.2 v3.0.0-preview.1
}
# run OPTIONS runs the script on the pretend node, without a terminal. The result is in $result.
run() {
    NODE="$node" PATH="$work/bin:$PATH" IBRAMENU_RELEASES_API=http://127.0.0.1:18092/releases \
        IBRAMENU_DOWNLOADS=http://127.0.0.1:18092 setsid bash "$script" "$@" >"$work/out" 2>&1 </dev/null
    result=$?
}
untouched() {
    not_called '^pct (stop|destroy|set|exec|push|start|create) (100|104)( |$)' "$1: the guests that were there are not touched"
}

echo "Install"
fresh
run --yes
[ "$result" = 0 ] && pass "it finishes" || fail "it finishes"
called '^pct create 105 local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst --hostname ibramenu --cores 1 --memory 512 --rootfs local-lvm:4 --net0 name=eth0,bridge=vmbr0,ip=dhcp --unprivileged 1 --features nesting=1 --onboot 1 --tags ibramenu ' "it creates one small unprivileged container on the next free ID"
called '^pveam download local debian-13-standard_13.1-2_amd64.tar.zst$' "it downloads the newest Debian 13 template when there is none"
[ "$(cat "$node/guests/105/installed" 2>/dev/null)" = 3.0.0-preview.3 ] && pass "the newest release is installed inside by the installer of the package" || fail "the newest release is installed inside by the installer of the package"
[ -z "$(ls "$node/guests/105/root")" ] && pass "the package is cleared away inside" || fail "the package is cleared away inside"
said "The package matches its published checksum." "it says that the download was checked"
said "Setup code ABCD-1234" "it shows what the installer printed"
said "https://192.0.2.10:8090" "it says where to open IBRAMENU"
said "bash proxmox-install.sh --update 105" "it says how to update"
said "pct stop 105 && pct destroy 105" "it says how to remove it"
untouched "install"

echo "Before anything is created"
fresh
run
[ "$result" = 0 ] && pass "without a terminal and without --yes it ends" || fail "without a terminal and without --yes it ends"
said "This creates one new container" "it shows what it would create"
said "Nothing was changed." "it says that nothing was changed"
not_called '^(pct (create|start|push)|pveam (update|download))' "nothing was created or downloaded"
fresh
releases 2.5 v3.0.0-preview.1
run --yes
[ "$result" != 0 ] && pass "a release without a package stops it" || fail "a release without a package stops it"
said "3.0.0-preview.1 has none" "it says that the first preview has no package"
not_called '^(pct create|pveam download)' "nothing was created for a release without a package"
fresh
run --yes --version 3.0.8
[ "$result" != 0 ] && pass "a download that doesn't match its checksum stops it" || fail "a download that doesn't match its checksum stops it"
said "doesn't match its checksum" "it says that the checksum doesn't match"
not_called '^(pct create|pveam download)' "nothing was created after a wrong checksum"
fresh
run --yes --id 104
[ "$result" != 0 ] && pass "an ID that is in use is refused" || fail "an ID that is in use is refused"
untouched "ID in use"
for options in "--bridge vmbr9" "--storage local" "--storage offline" "--address 192.0.2.5/24" "--gateway 192.0.2.1" "--hostname Bad_Name" "--id 7" "--version 2.5" "--nonsense"; do
    fresh
    # shellcheck disable=SC2086 # the options are words
    run --yes $options
    if [ "$result" != 0 ] && ! grep -qE '^(pct create|pveam download)' "$node/calls"; then pass "refused, with nothing created: $options"; else fail "refused, with nothing created: $options"; fi
done
fresh
PVE=7.4.1 run --yes
[ "$result" != 0 ] && pass "Proxmox VE 7 is refused" || fail "Proxmox VE 7 is refused"

echo "Choices"
fresh
echo "local:vztmpl/debian-13-standard_13.0-1_amd64.tar.zst 120MB" >"$node/templates"
run --yes --id 300 --hostname menu --version v3.0.0-preview.2 --address 192.0.2.5/24 --gateway 192.0.2.1
[ "$result" = 0 ] && pass "it finishes with choices of your own" || fail "it finishes with choices of your own"
called '^pct create 300 local:vztmpl/debian-13-standard_13.0-1_amd64.tar.zst --hostname menu .* --net0 name=eth0,bridge=vmbr0,ip=192.0.2.5/24,gw=192.0.2.1 ' "it uses the ID, name and fixed address that were given"
not_called '^pveam (update|download)' "a template that is on the node is used as it is"
[ "$(cat "$node/guests/300/installed" 2>/dev/null)" = 3.0.0-preview.2 ] && pass "the version that was asked for is installed" || fail "the version that was asked for is installed"
fresh
echo "backupbox:vztmpl/debian-13-standard_13.0-1_amd64.tar.zst 120MB" >"$node/templates"
run --yes
called '^pct create 105 backupbox:vztmpl/debian-13-standard_13.0-1_amd64.tar.zst ' "a template on another storage is used where it is"
not_called '^pveam (update|download)' "and nothing is downloaded for it"
fresh
run --yes --template-storage backupbox
called '^pveam download backupbox debian-13-standard_13.1-2_amd64.tar.zst$' "the template goes to the storage that was named"
fresh
run --yes --template-storage nowhere
[ "$result" != 0 ] && pass "a template storage that doesn't exist is refused" || fail "a template storage that doesn't exist is refused"
not_called '^(pct create|pveam download)' "and nothing was created for it"
fresh
run --yes --package "$work/served/v3.0.0-preview.2/ibramenu-3.0.0-preview.2-linux-amd64.tar.gz"
[ "$(cat "$node/guests/105/installed" 2>/dev/null)" = 3.0.0-preview.2 ] && pass "a package of your own is installed without a download" || fail "a package of your own is installed without a download"
said "your own file, not checked" "it says that a package of your own isn't checked"
fresh
ADDRESS="" run --yes
[ "$result" = 0 ] && pass "a container without an address is still installed" || fail "a container without an address is still installed"
said "has no address yet" "it says that the container has no address"

echo "When a step fails"
fresh
run --yes --version 3.0.9
[ "$result" != 0 ] && pass "a failed install inside ends with a failure" || fail "a failed install inside ends with a failure"
said "the service did not start" "it shows what the installer printed"
[ ! -e "$node/guests/105" ] && pass "the container of this run is removed" || fail "the container of this run is removed"
said "Container 105 is removed. Nothing else was changed." "it says that it was removed"
untouched "failed install"
fresh
run --yes --keep --version 3.0.9
[ -e "$node/guests/105" ] && pass "with --keep the container stays" || fail "with --keep the container stays"
said "Container 105 is kept." "it says that it is kept"
fresh
BREAK=start run --yes
[ "$result" != 0 ] && [ ! -e "$node/guests/105" ] && pass "a container that doesn't start is removed" || fail "a container that doesn't start is removed"
fresh
# Someone else takes the ID between the question and the creation.
mkdir -p "$node/guests/105" && echo "someone's new guest" >"$node/guests/105/config"
run --yes
[ "$result" != 0 ] && pass "an ID that was taken meanwhile ends with a failure" || fail "an ID that was taken meanwhile ends with a failure"
not_called '^pct (stop|destroy) ' "a guest without this run's mark is never removed"
[ "$(cat "$node/guests/105/config")" = "someone's new guest" ] && pass "that guest is as it was" || fail "that guest is as it was"

echo "Update"
fresh
run --yes
run --yes --update 105
[ "$result" = 0 ] && pass "an update finishes" || fail "an update finishes"
not_called '^pct create 1[^0]' "an update creates nothing"
[ "$(grep -c '^pct create' "$node/calls")" = 1 ] && pass "there is still one container" || fail "there is still one container"
run --yes --update 105 --version 3.0.0-preview.2
[ "$(cat "$node/guests/105/installed")" = 3.0.0-preview.2 ] && pass "an update to a named version installs it" || fail "an update to a named version installs it"
run --yes --update 105 --version 3.0.9
[ "$result" != 0 ] && [ -e "$node/guests/105" ] && pass "a failed update leaves the container in place" || fail "a failed update leaves the container in place"
not_called '^pct (stop|destroy) ' "an update never stops or removes a container"
run --update 105
said "Nothing was changed." "an update asks first"
run --yes --update 104
[ "$result" != 0 ] && pass "a container without IBRAMENU is refused" || fail "a container without IBRAMENU is refused"
said "doesn't hold an IBRAMENU" "it says why"
not_called '^pct (push|stop|destroy|start) 104' "that container is not touched"
run --yes --update 100
[ "$result" != 0 ] && pass "a guest that isn't a running container is refused" || fail "a guest that isn't a running container is refused"

echo
if bash "$script" --help | grep -q '^  bash proxmox-install.sh --update ID'; then pass "--help shows the options"; else fail "--help shows the options"; fi
echo "$checks checks, $fails failed"
[ "$fails" = 0 ]
