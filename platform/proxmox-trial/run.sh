#!/bin/bash
# A trial: installs a real Proxmox VE in a virtual machine on this computer,
# connects IBRAMENU to it with IBRAMENU's own setup command, and lets
# IBRAMENU act on a real container there:
#
#   proxmox-trial/run.sh            the newest Proxmox VE 9
#   proxmox-trial/run.sh 8          the newest Proxmox VE 8
#
# It answers one question: can GitHub's test machines run a real Proxmox VE
# within their memory and a sensible time, so that the checks no longer
# depend on a stand-in and on one person's server? It prints how long each
# step took. It is not part of the checks that a merge waits for.
#
# Needs a throwaway Linux machine with KVM, Docker, Go, curl, jq and about
# 12 GB of free memory and 30 GB of disk: it installs QEMU with apt and
# downloads the Proxmox VE installer (1.7 GB) from Proxmox's own server.
# Everything it makes is in one temporary folder and one virtual machine
# that is reachable only from this computer.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

major="${1:-9}"
work="${IBRAMENU_TRIAL_WORK:-$(mktemp -d)}"
mkdir -p "$work"
summary="${GITHUB_STEP_SUMMARY:-$work/summary.md}"
downloads="https://enterprise.proxmox.com/iso"
ssh_port=2222
api_port=8006
address=127.0.0.1:18095
checks=0
fails=0

cleanup() {
    [ ! -f "$work/qemu.pid" ] || sudo kill "$(sudo cat "$work/qemu.pid")" 2>/dev/null
    [ -z "${ibramenu_pid:-}" ] || kill "$ibramenu_pid" 2>/dev/null
    [ -n "${IBRAMENU_TRIAL_WORK:-}" ] || sudo rm -rf "$work"
}
trap cleanup EXIT

started=$SECONDS
last=$SECONDS
echo "| Step | Took | Result |" >>"$summary"
echo "|---|---|---|" >>"$summary"
# took sets "spent" to the time since the step before.
took() { local s=$((SECONDS - last)); last=$SECONDS; spent="$(printf '%dm %02ds' $((s / 60)) $((s % 60)))"; }
pass() { checks=$((checks + 1)); took; echo "  ok    $1  ($spent)"; echo "| $1 | $spent | ok |" >>"$summary"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); took; echo "  FAIL  $1  ($spent)"; [ -z "${2:-}" ] || echo "$2" | tail -30 | sed 's/^/        /'; echo "| $1 | $spent | **failed** |" >>"$summary"; }
stop() { fail "$1" "${2:-}"; finish; }
finish() {
    local s=$((SECONDS - started))
    echo >>"$summary"
    echo "Proxmox VE ${pve_version:-?}, $(nproc) processors and $(free -g | awk '/^Mem:/{print $2}') GB of memory on this machine. Whole run: $((s / 60)) min $((s % 60)) s. $fails of $checks steps failed." >>"$summary"
    echo
    if [ "$fails" -gt 0 ]; then echo "FAILED: $fails of $checks steps, after $((s / 60)) min"; exit 1; fi
    echo "ok    a real Proxmox VE ${pve_version:-} and IBRAMENU against it: $checks steps in $((s / 60)) min $((s % 60)) s"
    exit 0
}
on_pve() { ssh -q -i "$work/key" -p "$ssh_port" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 root@127.0.0.1 "$@"; }

echo "1. This machine"
[ -e /dev/kvm ] || stop "this machine has KVM" "/dev/kvm is missing"
# GitHub's machines have KVM, and leave it to root.
echo 'KERNEL=="kvm", GROUP="kvm", MODE="0666", OPTIONS+="static_node=kvm"' | sudo tee /etc/udev/rules.d/99-kvm4all.rules >/dev/null
sudo udevadm control --reload-rules && sudo udevadm trigger --name-match=kvm
out="$(sudo apt-get update -q 2>&1 && sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends qemu-system-x86 qemu-utils 2>&1)" ||
    stop "QEMU is installed" "$out"
pass "this machine has KVM, and QEMU is installed"

echo "2. The installer of Proxmox VE $major"
iso="$(curl -fsSL "$downloads/" | grep -o "proxmox-ve_$major\.[0-9]*-[0-9]*\.iso" | sort -uV | tail -1)"
[ -n "$iso" ] || stop "Proxmox lists an installer for version $major" "nothing like proxmox-ve_$major.N-N.iso at $downloads/"
if [ ! -f "$work/$iso" ]; then
    curl -fsSL --retry 3 -o "$work/$iso" "$downloads/$iso" || stop "the installer $iso is downloaded"
fi
# The checksum comes from the same server, so this guards against a damaged download only.
sum="$(curl -fsSL "$downloads/$iso.sha256" 2>/dev/null | grep -o '[0-9a-f]\{64\}' | head -1)"
[ -n "$sum" ] || sum="$(curl -fsSL "$downloads/SHA256SUMS" 2>/dev/null | grep " $iso\$" | grep -o '^[0-9a-f]\{64\}')"
if [ -n "$sum" ]; then
    [ "$(sha256sum "$work/$iso" | cut -d' ' -f1)" = "$sum" ] || stop "the installer $iso is whole" "its checksum is not $sum"
    pass "$iso is downloaded, and its checksum fits"
else
    pass "$iso is downloaded (Proxmox's server gave no checksum to compare)"
fi

echo "3. An installer that asks nothing"
ssh-keygen -q -t ed25519 -N "" -f "$work/key" <<<y >/dev/null
sed -e "s|SSH_KEY|$(cat "$work/key.pub")|" -e "s|ROOT_PASSWORD|$(head -c 18 /dev/urandom | base64 | tr -d '/+=')|" proxmox-trial/answer.toml >"$work/answer.toml"
# Proxmox's own tool for this is a Debian package, so it runs in a Debian container.
out="$(docker run --rm -v "$work:/work" debian:trixie-slim sh -ec '
    apt-get update -q >/dev/null
    apt-get install -y -q --no-install-recommends ca-certificates wget xorriso >/dev/null
    wget -q https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg -O /usr/share/keyrings/proxmox-archive-keyring.gpg
    echo "136673be77aba35dcce385b28737689ad64fd785a797e57897589aed08db6e45  /usr/share/keyrings/proxmox-archive-keyring.gpg" | sha256sum -c - >/dev/null
    printf "Types: deb\nURIs: http://download.proxmox.com/debian/pve\nSuites: trixie\nComponents: pve-no-subscription\nSigned-By: /usr/share/keyrings/proxmox-archive-keyring.gpg\n" >/etc/apt/sources.list.d/pve.sources
    apt-get update -q >/dev/null
    apt-get install -y -q --no-install-recommends proxmox-auto-install-assistant >/dev/null
    proxmox-auto-install-assistant validate-answer /work/answer.toml
    proxmox-auto-install-assistant prepare-iso "/work/'"$iso"'" --fetch-from iso --answer-file /work/answer.toml --output /work/auto.iso
    chmod 644 /work/auto.iso' 2>&1)" && [ -f "$work/auto.iso" ] || stop "the installer is prepared with its answers" "$out"
pass "the installer is prepared with its answers"

echo "4. Install Proxmox VE"
qemu-img create -q -f qcow2 "$work/disk.qcow2" 24G
machine=(-enable-kvm -cpu host -smp 3 -m 8192 -display none
    -drive "file=$work/disk.qcow2,if=none,id=disk,format=qcow2,cache=unsafe,discard=unmap"
    -device virtio-scsi-pci -device scsi-hd,drive=disk
    -device virtio-net-pci,netdev=net)
# The installer turns the machine off when it is done.
if ! sudo timeout 1500 qemu-system-x86_64 "${machine[@]}" -netdev user,id=net \
    -cdrom "$work/auto.iso" -boot d -serial "file:$work/install.log" >"$work/qemu-install.log" 2>&1; then
    stop "Proxmox VE installs by itself" "$(cat "$work/qemu-install.log"; sudo tail -c 3000 "$work/install.log" 2>/dev/null)"
fi
pass "Proxmox VE installs by itself and turns the machine off (disk: $(du -h "$work/disk.qcow2" | cut -f1))"

echo "5. Start it"
sudo qemu-system-x86_64 "${machine[@]}" \
    -netdev "user,id=net,hostfwd=tcp:127.0.0.1:$ssh_port-:22,hostfwd=tcp:127.0.0.1:$api_port-:8006" \
    -serial "file:$work/boot.log" -daemonize -pidfile "$work/qemu.pid" || stop "the installed machine starts"
pve_version=""
for _ in $(seq 90); do
    pve_version="$(on_pve pveversion 2>/dev/null | sed -n 's#^pve-manager/\([^ /]*\).*#\1#p')"
    [ -n "$pve_version" ] && break
    sleep 5
done
[ -n "$pve_version" ] || stop "Proxmox VE answers over SSH" "$(sudo tail -c 2000 "$work/boot.log" 2>/dev/null)"
for _ in $(seq 60); do curl -sk -o /dev/null "https://127.0.0.1:$api_port/api2/json/version" && break; sleep 2; done
node="$(on_pve hostname)"
pass "Proxmox VE $pve_version is up: node $node, $(on_pve nproc) processors, $(on_pve free -m | awk '/^Mem:/{print $2}') MB of memory"

echo "6. Connect IBRAMENU with its own setup command"
go build -o "$work/ibramenu" ./cmd/ibramenu || stop "IBRAMENU is built"
mkdir -p "$work/data"
IBRAMENU_UPDATE_CHECK=off IBRAMENU_LISTEN="$address" IBRAMENU_DATA_DIR="$work/data" "$work/ibramenu" 2>"$work/ibramenu.log" &
ibramenu_pid=$!
for _ in $(seq 100); do curl -sf --noproxy 127.0.0.1 "http://$address/api/v1/health" >/dev/null && break; sleep 0.1; done
api() { # api METHOD PATH [JSON]
    curl -s --noproxy 127.0.0.1 -b "$work/cookies" -c "$work/cookies" -X "$1" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://$address/api/v1/$2"
}
code="$(sed -n 's/.*"setup code"=//p' "$work/ibramenu.log" | head -1)"
api POST setup "{\"code\":\"$code\",\"name\":\"ada\",\"password\":\"correct horse battery\"}" | grep -q signed-in ||
    stop "IBRAMENU is set up" "$(tail -5 "$work/ibramenu.log")"
api POST proxmox/setup-command '{"look":true,"control":true,"create":true,"templates":true}' | jq -r .command >"$work/setup-command.sh"
out="$(on_pve bash -s <"$work/setup-command.sh" 2>&1)"
setup_code="$(grep -o 'ibramenu-pve-[A-Za-z0-9+/=]*' <<<"$out" | tail -1)"
if [ -n "$setup_code" ]; then pass "the setup command runs on a real node and prints a setup code"
else stop "the setup command runs on a real node and prints a setup code" "$out"; fi
answer="$(api POST proxmox "{\"address\":\"127.0.0.1:$api_port\",\"code\":\"$setup_code\"}")"
if [ "$(jq -r .state <<<"$answer")" = confirm-certificate ]; then
    answer="$(api POST proxmox "{\"address\":\"127.0.0.1:$api_port\",\"code\":\"$setup_code\",\"fingerprint\":\"$(jq -r .fingerprint <<<"$answer")\"}")"
fi
if [ "$(jq -r .state <<<"$answer")" = connected ]; then pass "IBRAMENU connects with the code: $(jq -c '[.levels[]? | "\(.level): \(.problem // "ready")"]' <<<"$answer")"
else stop "IBRAMENU connects with the code" "$answer"; fi
id="$(jq -r .connection.id <<<"$answer")"
inventory="$(api GET "proxmox/$id/inventory")"
if jq -e --arg node "$node" '[.nodes[]? | select(.name == $node)] | length == 1' <<<"$inventory" >/dev/null; then
    pass "the inventory names the node, and storage: $(jq -c '[.storage[]?.name] // []' <<<"$inventory" 2>/dev/null)"
else fail "the inventory names the node" "$inventory"; fi

echo "7. A real container"
out="$(on_pve 'pveam update >/dev/null 2>&1; template="$(pveam available --section system | awk "{print \$2}" | grep "^debian-13-standard.*amd64" | tail -1)"; [ -n "$template" ] && pveam download local "$template" >/dev/null 2>&1 && echo "$template"' 2>&1)"
template="$(tail -1 <<<"$out")"
case "$template" in debian-13-*) pass "the node downloads a Debian 13 template: $template" ;; *) stop "the node downloads a Debian 13 template" "$out" ;; esac
# The container gets a fixed address. With ip=dhcp, QEMU's own network hands it 10.0.2.15,
# the address that the node already has, and the node can't be reached any more.
out="$(on_pve pct create 9001 "local:vztmpl/$template" --hostname trial-guest --memory 512 --cores 1 --rootfs local-lvm:2 \
    --net0 name=eth0,bridge=vmbr0,ip=10.0.2.50/24,gw=10.0.2.2 --unprivileged 1 2>&1)" && pass "a container is created on the node" || stop "a container is created on the node" "$out"

wait_for_job() { # wait_for_job ACTION [SECONDS]: until the newest job of that action has ended
    local jobs=""
    for _ in $(seq $((${2:-120}))); do
        jobs="$(api GET "proxmox/$id/jobs")"
        state="$(jq -r --arg action "$1" '[.jobs[] | select(.action == $action)][0].state // ""' <<<"$jobs")"
        case "$state" in ok) return 0 ;; failed) echo "$jobs" | jq -c '.jobs[0]'; return 1 ;; esac
        sleep 1
    done
    echo "$jobs" | jq -c '.jobs[0:2]'
    return 1
}
act() { # act WHAT ACTION JSON [SECONDS]
    local out
    out="$(api POST "proxmox/$id/guests/9001/actions" "$3")"
    if grep -q '"error"' <<<"$out"; then fail "$1" "$out"; return 1; fi
    if out="$(wait_for_job "$2" "${4:-120}")"; then pass "$1"; else fail "$1" "$out"; return 1; fi
}
guest_status() { api GET "proxmox/$id/inventory" | jq -r '[.guests[]? | select(.id == 9001)][0].status // ""'; }
[ -n "$(guest_status)" ] && pass "IBRAMENU lists the new container (status: $(guest_status))" || fail "IBRAMENU lists the new container" "$(api GET "proxmox/$id/inventory" | head -c 1500)"
act "IBRAMENU starts it" start '{"action":"start"}'
# Proxmox refreshes the list that the inventory is read from every ten seconds or so, so
# IBRAMENU may say "stopped" for a moment after the start has ended.
for _ in $(seq 15); do [ "$(guest_status)" = running ] && break; sleep 2; done
[ "$(guest_status)" = running ] && [ "$(on_pve pct status 9001)" = "status: running" ] && pass "Proxmox and IBRAMENU both say that it runs" || fail "Proxmox and IBRAMENU both say that it runs" "$(guest_status) / $(on_pve pct status 9001)"
act "IBRAMENU takes a snapshot" snapshot '{"action":"snapshot","snapshot":"trial"}'
on_pve pct listsnapshot 9001 | grep -q trial && api GET "proxmox/$id/guests/9001/snapshots" | grep -q '"name":"trial"' &&
    pass "the snapshot is in Proxmox and in IBRAMENU's list" || fail "the snapshot is in Proxmox and in IBRAMENU's list" "$(on_pve pct listsnapshot 9001)"
act "IBRAMENU backs it up" backup '{"action":"backup","storage":"local","mode":"snapshot"}' 300
api GET "proxmox/$id/guests/9001/backups" | grep -q '"storage":"local"' && pass "the backup is in IBRAMENU's list" || fail "the backup is in IBRAMENU's list" "$(api GET "proxmox/$id/guests/9001/backups")"
act "IBRAMENU shuts it down" shutdown '{"action":"shutdown"}' 180
[ "$(on_pve pct status 9001)" = "status: stopped" ] && pass "Proxmox says that it is stopped" || fail "Proxmox says that it is stopped" "$(on_pve pct status 9001)"

finish
