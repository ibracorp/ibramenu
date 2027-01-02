#!/bin/bash
# Tests the agent for Linux servers with the finished programs, in disposable
# containers: an IBRAMENU server, a Debian "server" and an Ubuntu "server".
# It adds both through the web interface's API and then plays a stranger, a
# server with the wrong key, and an attacker inside the agent's network half.
#
# Needs Docker and jq. Touches nothing outside its own containers and a
# temporary folder. Build first with: make build
# The containers have no systemd: test-agent-machine.sh covers that.
set -u
cd "$(dirname "${BASH_SOURCE[0]}")"
[ -x bin/ibramenu ] && [ -x "bin/agents/ibramenu-agent-linux-$(go env GOARCH)" ] || { echo "run 'make build' first"; exit 1; }

run="ibramenu-agent-test-$$"
work="$(mktemp -d)"
chmod 755 "$work"
server="$run-server"
debian="$run-debian"
ubuntu="$run-ubuntu"
checks=0
fails=0

cleanup() {
    docker rm -f "$server" "$debian" "$ubuntu" >/dev/null 2>&1
    docker network rm "$run" >/dev/null 2>&1
    rm -rf "$work"
}
trap cleanup EXIT

pass() { checks=$((checks + 1)); echo "  ok    $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -z "${2:-}" ] || echo "        $2"; }
# check WHAT COMMAND...: passes when the command succeeds.
check() { local what=$1; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi; }
# refuse WHAT COMMAND...: passes when the command fails.
refuse() { local what=$1; shift; if "$@" >/dev/null 2>&1; then fail "$what"; else pass "$what"; fi; }
section() { echo; echo "$1"; }

api() { # api METHOD PATH [JSON]
    curl -s --noproxy 127.0.0.1 -b "$work/cookies" -c "$work/cookies" -X "$1" -H 'Content-Type: application/json' \
        ${3:+-d "$3"} "http://127.0.0.1:$web_port/api/v1/$2"
}
host() { api GET hosts | jq -c --arg name "$1" '.hosts[] | select(.name == $name)'; }
# wait_for NAME FILTER [SECONDS]: until jq's FILTER is true for the host.
wait_for() {
    for _ in $(seq $((${3:-20} * 4))); do
        [ "$(host "$1" | jq "$2" 2>/dev/null)" = true ] && return 0
        sleep 0.25
    done
    return 1
}
new_code() { api POST hosts/codes '{}' | jq -r .code; }
agent=/usr/local/lib/ibramenu-agent/ibramenu-agent
# Only the agent's own processes are matched, by their whole command line,
# so that a test's own shell is never taken for one of them.
# as_user CONTAINER USER COMMAND...: runs without root, as that user.
as_user() { local c=$1 u=$2; shift 2; docker exec -i "$c" setpriv --reuid "$u" --regid "$u" --clear-groups "$@"; }
link_status() { # prints the status of the agent's network half
    docker exec -e agent=$agent "$1" sh -c 'for p in /proc/[0-9]*; do
        if tr "\0" " " <$p/cmdline 2>/dev/null | grep -qx "$agent link "; then cat $p/status; fi; done'
}

section "Starting IBRAMENU, a Debian server and an Ubuntu server"
mkdir "$work/data" "$work/served"
chmod 777 "$work/data"
# The agents of this test accept releases signed with a key made here.
arch="$(go env GOARCH)"
release_public="$(go run ./cmd/ibramenu-release keygen "$work/release.key")" || exit 1
build_agent() { # build_agent VERSION FILE
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$1 -X github.com/ibracorp/ibramenu/platform/internal/agent/release.PublicKeys=$release_public" \
        -o "$2" ./cmd/ibramenu-agent
}
build_agent 3.0.0 "$work/served/ibramenu-agent-linux-$arch" || exit 1
cp "$work/served/ibramenu-agent-linux-$arch" "$work/served/first"
docker network create "$run" >/dev/null || exit 1
docker run -d --name "$server" --network "$run" -p 127.0.0.1::8090 -v "$PWD/bin:/app:ro" -v "$work/data:/data" -v "$work/served:/served:ro" \
    -e IBRAMENU_LISTEN=0.0.0.0:8090 -e IBRAMENU_HTTPS=off -e IBRAMENU_DATA_DIR=/data -e IBRAMENU_AGENT_DIR=/served debian:bookworm-slim /app/ibramenu >/dev/null || exit 1
for h in "$debian=debian:bookworm-slim" "$ubuntu=ubuntu:24.04"; do
    docker run -d --name "${h%%=*}" --hostname "${h%%=*}" --network "$run" -v "$work/served/first:/agents-first:ro" "${h#*=}" sleep infinity >/dev/null || exit 1
    # What the install script does on a real server, without systemd.
    docker exec "${h%%=*}" sh -c "umask 022 && mkdir -p /usr/local/lib/ibramenu-agent &&
        cp /agents-first $agent &&
        useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin ibramenu-agent" || exit 1
done
web_port="$(docker port "$server" 8090 | head -1 | sed 's/.*://')"
for _ in $(seq 50); do curl -sf --noproxy 127.0.0.1 "http://127.0.0.1:$web_port/api/v1/health" >/dev/null && break; sleep 0.2; done
setup_code="$(docker logs "$server" 2>&1 | sed -n 's/.*"setup code"=//p')"
api POST setup "{\"code\":\"$setup_code\",\"name\":\"ada\",\"password\":\"correct horse battery\"}" | grep -q signed-in || {
    echo "setup failed"; docker logs "$server"; exit 1; }
pin="$(api GET hosts | jq -r .agentPort.pin)"
url="https://$server:8443"
echo "  the key of the agent port: $pin"

section "1. Adding a server: a single-use code and a pinned key"
check "IBRAMENU has an agent to hand out for this kind of processor" \
    sh -c "curl -s --noproxy 127.0.0.1 -b '$work/cookies' http://127.0.0.1:$web_port/api/v1/hosts | jq -e '.agentPort.architectures | index(\"$(go env GOARCH)\")'"
code="$(new_code)"
out="$(docker exec "$debian" $agent enrol --server "$url" --pin "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" --code "$code" 2>&1)"
if grep -q "pinned fingerprint" <<<"$out"; then pass "the agent refuses an IBRAMENU whose key is not the one in the command"; else fail "an IBRAMENU with the wrong key" "$out"; fi
refuse "a wrong code is refused" docker exec "$debian" $agent enrol --server "$url" --pin "$pin" --code WRONGCODE
refuse "a level that does not exist is refused before anything is sent" docker exec "$debian" $agent enrol --server "$url" --pin "$pin" --code "$code" --system root
check "the Debian server is added with the code" docker exec "$debian" $agent enrol --server "$url" --pin "$pin" --code "$code"
refuse "the same code is refused a second time" docker exec "$ubuntu" $agent enrol --server "$url" --pin "$pin" --code "$code"
check "the Ubuntu server is added with a new code, with Docker off" \
    docker exec "$ubuntu" $agent enrol --server "$url" --pin "$pin" --code "$(new_code)" --docker off
refuse "a server is added only once" docker exec "$debian" $agent enrol --server "$url" --pin "$pin" --code "$(new_code)"
refuse "the code is not in the database, only its hash" grep -aq "$code" "$work/data/ibramenu.db" "$work/data/ibramenu.db-wal"
check "both are listed, and neither is connected before its agent runs" \
    [ "$(api GET hosts | jq -c '[.hosts[] | .connected]')" = "[false,false]" ]

# A new version of the agent gets 8 seconds to reach IBRAMENU, instead of 3 minutes.
for h in "$debian" "$ubuntu"; do docker exec -d -e IBRAMENU_AGENT_TRIAL_WAIT=8 "$h" sh -c "exec $agent run >>/var/log/agent.log 2>&1"; done

section "2. What IBRAMENU shows"
if wait_for "$debian" '.connected and (.facts.os | startswith("Debian GNU/Linux 12"))'; then
    pass "the Debian server is connected and shows its system: $(host "$debian" | jq -r '.facts | "\(.os), kernel \(.kernel), \(.cpus) CPUs"')"
else fail "the Debian server shows its system" "$(host "$debian")"; fi
if wait_for "$ubuntu" '.connected and (.facts.os | startswith("Ubuntu 24.04"))'; then
    pass "the Ubuntu server is connected and shows its system"
else fail "the Ubuntu server shows its system" "$(host "$ubuntu")"; fi
check "memory, disk and uptime are filled in" \
    [ "$(host "$debian" | jq '.facts | .memoryTotal > 0 and .memoryUsed > 0 and .diskTotal > .diskUsed and .diskUsed > 0 and .uptimeSeconds > 0')" = true ]
check "each server reports what it allows, as typed on it" \
    [ "$(host "$debian" | jq -c .limits)$(host "$ubuntu" | jq -c .limits)" = '{"system":"read-only","services":"read-only","docker":"read-only"}{"system":"read-only","services":"read-only","docker":"off"}' ]
check "adding a server is in the audit log, with who made the code" \
    sh -c "docker logs $server 2>&1 | grep 'audit' | grep 'user=ada' | grep -q 'add Linux server'"

section "3. The agent's own rights on the server"
for h in "$debian" "$ubuntu"; do
    status="$(link_status "$h")"
    uid="$(awk '/^Uid:/{print $2}' <<<"$status" | head -1)"
    caps="$(awk '/^CapEff:/{print $2}' <<<"$status" | head -1)"
    groups="$(awk '/^Groups:/{print $2}' <<<"$status" | head -1)"
    if [ -n "$uid" ] && [ "$uid" != 0 ] && [ "$caps" = 0000000000000000 ] && [ -z "$groups" ]; then
        pass "$h: the half that talks to the network runs without root, capabilities or extra groups"
    else fail "$h: the network half has no rights" "uid=$uid caps=$caps groups=$groups"; fi
done
memory="$(docker exec -e agent=$agent "$debian" sh -c 'for p in /proc/[0-9]*; do if tr "\0" " " <$p/cmdline 2>/dev/null | grep -qxE "$agent (run|link) "; then awk "/^VmRSS:/{print \$2}" $p/status; fi; done' | awk '{s+=$1} END {print int(s/1024)}')"
echo "  note  memory in use by both halves of the agent: ${memory:-?} MB, program size: $(du -m "bin/agents/ibramenu-agent-linux-$(go env GOARCH)" | cut -f1) MB"
refuse "the network half cannot change what the server allows" as_user "$debian" ibramenu-agent sh -c 'echo x >>/etc/ibramenu-agent/policy.json'
refuse "the network half cannot replace the agent program" as_user "$debian" ibramenu-agent sh -c "echo x >>$agent || touch /usr/local/lib/ibramenu-agent/x"
refuse "another user on the server cannot read the agent's key" as_user "$debian" nobody cat /var/lib/ibramenu-agent/agent.key
refuse "another user on the server cannot reach the root half" as_user "$debian" nobody sh -c ': >/run/ibramenu-agent/helper.sock || ls /run/ibramenu-agent'
refuse "the network half refuses to run as root" docker exec "$debian" $agent link
check "the agent's key can only be read by its own user" [ "$(docker exec "$debian" stat -c '%U %a' /var/lib/ibramenu-agent/agent.key)" = "ibramenu-agent 600" ]

section "4. Services and their logs"
# The containers have no systemd, so two stand-ins answer and note how they were called.
docker exec -i "$debian" sh -c 'cat >/usr/bin/systemctl && chmod 755 /usr/bin/systemctl' <<'FAKE'
#!/bin/sh
echo "systemctl $*" >>/var/log/called.log
echo "  cron.service   loaded active   running Regular background program processing daemon"
echo "  nginx.service  loaded failed   failed  A high performance web server"
echo "  tmp.mount      loaded active   mounted not a service"
FAKE
docker exec -i "$debian" sh -c 'cat >/usr/bin/journalctl && chmod 755 /usr/bin/journalctl' <<'FAKE'
#!/bin/sh
echo "journalctl $*" >>/var/log/called.log
echo "2026-12-28T10:00:00+1100 media nginx[1]: bind() to 0.0.0.0:80 failed"
FAKE
id="$(host "$debian" | jq .id)"
check "IBRAMENU lists the server's services, the failed one first" \
    [ "$(api GET "hosts/$id/services" | jq -c '[.services[] | .unit + " " + .active]')" = '["nginx.service failed","cron.service active"]' ]
check "IBRAMENU reads the log of one service" \
    sh -c "curl -s --noproxy 127.0.0.1 -b '$work/cookies' 'http://127.0.0.1:$web_port/api/v1/hosts/$id/services/nginx.service/log?lines=50' | jq -e '.text | test(\"bind\\\\(\\\\) to 0.0.0.0:80 failed\")'"
check "a name that is not a service is refused by IBRAMENU" \
    sh -c "curl -s --noproxy 127.0.0.1 -b '$work/cookies' 'http://127.0.0.1:$web_port/api/v1/hosts/$id/services/--file=%2Fetc%2Fshadow/log' | grep -q 'valid service name'"
out="$(docker exec -i "$debian" $agent op <<<'{"op":"service.logs","params":{"unit":"nginx.service; touch /tmp/owned","lines":5}}')"
if [ "$(jq -r .code <<<"$out")" = invalid ]; then pass "the agent refuses a command hidden in a service name"; else fail "a command in a service name" "$out"; fi
check "the server ran exactly two commands for all of that, and none through a shell" \
    [ "$(docker exec "$debian" sh -c 'cat /var/log/called.log; ls /tmp/owned 2>/dev/null')" = "systemctl list-units --type=service --all --plain --no-legend --no-pager --full
journalctl --unit=nginx.service --lines=50 --no-pager --quiet --output=short-iso" ]

op() { docker exec -i "$1" $agent op <<<"$2"; }
section "5. Updates and restarting a service"
# A package source on the server's own disk: two packages are installed at
# version 1.0 and offered at 2.0. Setting up the first one takes a while.
docker exec -i "$debian" sh <<'SETUP' || exit 1
set -e
umask 022
mkdir -p /opt/repo
for name in ibramenu-demo ibramenu-other; do
    for v in 1.0 2.0; do
        d=/tmp/pkg-$name-$v
        mkdir -p "$d/DEBIAN"
        printf 'Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: Test <test@example.invalid>\nDescription: test package\n' "$name" "$v" >"$d/DEBIAN/control"
        if [ "$name-$v" = ibramenu-demo-2.0 ]; then
            printf '#!/bin/sh\nsleep 6\n' >"$d/DEBIAN/postinst"
            chmod 755 "$d/DEBIAN/postinst"
        fi
        if [ "$name-$v" = ibramenu-other-2.0 ]; then
            # This update breaks a service, for the patch run further down.
            printf '#!/bin/sh\necho broken.service >>/var/lib/failed-units\n' >"$d/DEBIAN/postinst"
            chmod 755 "$d/DEBIAN/postinst"
        fi
        dpkg-deb --build "$d" "/tmp/${name}_${v}_all.deb" >/dev/null
    done
    dpkg -i "/tmp/${name}_1.0_all.deb" >/dev/null
    cp "/tmp/${name}_2.0_all.deb" /opt/repo/
    {
        dpkg-deb -f "/opt/repo/${name}_2.0_all.deb"
        echo "Filename: ./${name}_2.0_all.deb"
        echo "Size: $(stat -c %s "/opt/repo/${name}_2.0_all.deb")"
        echo "SHA256: $(sha256sum "/opt/repo/${name}_2.0_all.deb" | cut -d' ' -f1)"
        echo
    } >>/opt/repo/Packages
done
rm -rf /etc/apt/sources.list /etc/apt/sources.list.d/*
echo 'deb [trusted=yes] file:/opt/repo ./' >/etc/apt/sources.list
apt-get update >/dev/null 2>&1
cat >/usr/bin/systemctl <<'FAKE'
#!/bin/sh
echo "systemctl $*" >>/var/log/called.log
[ "$1" = is-active ] && echo active
if [ "$1" = list-units ]; then
    echo "  cron.service loaded active running Cron"
    for unit in $(cat /var/lib/failed-units 2>/dev/null); do echo "  $unit loaded failed failed Broken by an update"; done
fi
exit 0
FAKE
SETUP
version() { docker exec "$debian" dpkg-query -W -f '${Version}' "$1"; }
install() { api POST "hosts/$id/updates/install" "{\"packages\":$1}"; }
# job_ends: waits until the newest change on the server has ended, and prints it.
job_ends() {
    for _ in $(seq 240); do
        job="$(api GET "hosts/$id/jobs" | jq -c '.jobs[0]')"
        case "$(jq -r .state <<<"$job")" in queued | running) sleep 0.25 ;; *) break ;; esac
    done
    echo "$job"
}
check "IBRAMENU lists the updates that wait on the server, with both versions" \
    [ "$(api GET "hosts/$id/updates" | jq -c '[.updates[] | .name + " " + .current + " " + .new]')" = '["ibramenu-demo 1.0 2.0","ibramenu-other 1.0 2.0"]' ]
out="$(install '[{"name":"ibramenu-demo","version":"2.0"}]')"
if grep -q "Changes to system are turned off" <<<"$out" && [ "$(version ibramenu-demo)" = 1.0 ]; then
    pass "a server that only allows reading is not asked to install anything"; else fail "installing on a read-only server" "$out"; fi
out="$(op "$debian" '{"op":"updates.install","params":{"packages":[{"name":"ibramenu-demo","version":"2.0"}]}}')"
if [ "$(jq -r .code <<<"$out")" = refused ] && [ "$(version ibramenu-demo)" = 1.0 ]; then
    pass "and its agent refuses it too, whoever asks"; else fail "the agent refuses on a read-only server" "$out"; fi

refuse "the command that changes a limit is for root only" as_user "$debian" ibramenu-agent $agent allow system=manage
refuse "it refuses a level that doesn't exist, and changes nothing" docker exec "$debian" $agent allow system=root
out="$(docker exec "$debian" $agent allow system=manage services=manage docker=off 2>&1)"
if grep -q "system manage, services manage, Docker off" <<<"$out" && [ "$(docker exec "$debian" stat -c '%U %a' /etc/ibramenu-agent/policy.json)" = "root 644" ]; then
    pass "root changes the limits with one command, without editing the file"; else fail "ibramenu-agent allow" "$out"; fi
if wait_for "$debian" '.connected and .limits.system == "manage"' 40; then pass "root on the server allows changes, and IBRAMENU sees it"; else fail "the new limit shows" "$(host "$debian")"; fi
install '[{"name":"ibramenu-demo","version":"9.9"}]' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "no longer offered at the approved version 9.9" <<<"$out" && [ "$(version ibramenu-demo)" = 1.0 ]; then
    pass "a version that was not offered is refused, and nothing is installed"; else fail "a version that was not offered" "$out"; fi
install '[{"name":"ibramenu-other","version":"2.0"},{"name":"adduser","version":"1"}]' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = failed ] && [ "$(version ibramenu-other)" = 1.0 ]; then
    pass "a package that has no update cannot ride along, and nothing is installed"; else fail "a package without an update" "$out"; fi
out="$(install '[{"name":"ibramenu-demo","version":"2.0 -o Dpkg::Pre-Invoke::=id"}]')"
if grep -q "Choose at least one update" <<<"$out"; then pass "an option hidden in a version never leaves IBRAMENU"; else fail "an option in a version" "$out"; fi

# The real thing, with IBRAMENU restarting while the server installs.
install '[{"name":"ibramenu-demo","version":"2.0"}]' >/dev/null
for _ in $(seq 40); do [ "$(api GET "hosts/$id/jobs" | jq -r '.jobs[0].state')" = running ] && break; sleep 0.25; done
check "the change is saved and marked as running once the agent has it" [ "$(api GET "hosts/$id/jobs" | jq -r '.jobs[0].state')" = running ]
check "meanwhile the server says that its package manager is in use" [ "$(api GET "hosts/$id/updates" | jq .busy)" = true ]
refuse "a second change on the same server has to wait" sh -c "curl -sf --noproxy 127.0.0.1 -b '$work/cookies' -X POST -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:$web_port/api/v1/hosts/$id/updates/fetch"
docker restart -t 10 "$server" >/dev/null
web_port="$(docker port "$server" 8090 | head -1 | sed 's/.*://')"
for _ in $(seq 50); do curl -sf --noproxy 127.0.0.1 "http://127.0.0.1:$web_port/api/v1/health" >/dev/null && break; sleep 0.2; done
check "after IBRAMENU restarts in the middle, the change still counts as running" [ "$(api GET "hosts/$id/jobs" | jq -r '.jobs[0].state')" = running ]
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = ok ] && [ "$(version ibramenu-demo)" = 2.0 ] && grep -q "Setting up ibramenu-demo (2.0)" <<<"$out"; then
    pass "the approved update is installed, and IBRAMENU learns how it ended despite its restart"; else fail "installing an approved update" "$out"; fi
check "what was not approved is left alone" [ "$(version ibramenu-other)" = 1.0 ]
check "the update was installed once" [ "$(docker exec "$debian" grep -c 'status installed ibramenu-demo:all 2.0' /var/log/dpkg.log)" = 1 ]
check "the list now offers only the other update, and the package manager is free again" \
    [ "$(api GET "hosts/$id/updates" | jq -c '[[.updates[].name], .busy // false]')" = '[["ibramenu-other"],false]' ]

api POST "hosts/$id/updates/fetch" '{}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r '.state + " " + .action' <<<"$out")" = "ok refresh-lists" ]; then pass "the server fetches its package lists when asked"; else fail "fetching package lists" "$out"; fi
api POST "hosts/$id/services/cron.service/restart" '{}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = ok ] && docker exec "$debian" grep -qx "systemctl restart -- cron.service" /var/log/called.log; then
    pass "a service is restarted, by one command with the name as its own argument"; else fail "restarting a service" "$out"; fi
out="$(api POST "hosts/$id/services/ibramenu-agent.service/restart" '{}' >/dev/null; job_ends)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "won't restart itself" <<<"$out"; then pass "the agent does not restart itself"; else fail "restarting the agent" "$out"; fi
out="$(api POST "hosts/$id/power" '{"action":"reboot"}' >/dev/null; job_ends)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "doesn't run systemd" <<<"$out"; then
    pass "a server without systemd is not rebooted"; else fail "rebooting without systemd" "$out"; fi
# The stand-in for systemctl only notes that it was called.
docker exec "$debian" mkdir -p /run/systemd/system
out="$(api POST "hosts/$id/power" '{"action":"reboot"}' >/dev/null; job_ends)"
check "a reboot is answered before it happens" sh -c "[ \"$(jq -r .state <<<"$out")\" = ok ] && ! docker exec $debian grep -qx 'systemctl reboot' /var/log/called.log"
sleep 5
check "the server is rebooted a few seconds later, by one command" docker exec "$debian" grep -qx "systemctl reboot" /var/log/called.log
docker exec "$debian" rmdir /run/systemd/system
refuse "anything but a reboot or a shutdown is refused by IBRAMENU" sh -c "curl -sf --noproxy 127.0.0.1 -b '$work/cookies' -X POST -H 'Content-Type: application/json' -d '{\"action\":\"halt\"}' http://127.0.0.1:$web_port/api/v1/hosts/$id/power"
check "every change is in the audit log with who asked and how it ended" \
    sh -c "docker logs $server 2>&1 | grep audit | grep 'user=ada' | grep 'install updates' | grep -q 'result=ok' &&
        docker logs $server 2>&1 | grep audit | grep 'restart service' | grep -q 'cron.service'"

section "6. A patch run stops at the first failed health check"
# The Ubuntu server gets an update of its own. On the Debian server, the
# update that is left breaks a service when it is installed.
docker exec -i "$ubuntu" sh <<'SETUP' || exit 1
set -e
umask 022
mkdir -p /opt/repo
for v in 1.0 2.0; do
    d=/tmp/pkg-$v
    mkdir -p "$d/DEBIAN"
    printf 'Package: ibramenu-demo\nVersion: %s\nArchitecture: all\nMaintainer: Test <test@example.invalid>\nDescription: test package\n' "$v" >"$d/DEBIAN/control"
    if [ "$v" = 2.0 ]; then
        printf '#!/bin/sh\nsleep 6\n' >"$d/DEBIAN/postinst"
        chmod 755 "$d/DEBIAN/postinst"
    fi
    dpkg-deb --build "$d" "/tmp/ibramenu-demo_${v}_all.deb" >/dev/null
done
dpkg -i /tmp/ibramenu-demo_1.0_all.deb >/dev/null
cp /tmp/ibramenu-demo_2.0_all.deb /opt/repo/
{
    dpkg-deb -f /opt/repo/ibramenu-demo_2.0_all.deb
    echo "Filename: ./ibramenu-demo_2.0_all.deb"
    echo "Size: $(stat -c %s /opt/repo/ibramenu-demo_2.0_all.deb)"
    echo "SHA256: $(sha256sum /opt/repo/ibramenu-demo_2.0_all.deb | cut -d' ' -f1)"
    echo
} >/opt/repo/Packages
rm -rf /etc/apt/sources.list /etc/apt/sources.list.d/*
echo 'deb [trusted=yes] file:/opt/repo ./' >/etc/apt/sources.list
apt-get update >/dev/null 2>&1
printf '#!/bin/sh\n[ "$1" = list-units ] && echo "  cron.service loaded active running Cron"\nexit 0\n' >/usr/bin/systemctl
chmod 755 /usr/bin/systemctl
echo '{"system":"manage","services":"read-only","docker":"off"}' >/etc/ibramenu-agent/policy.json
SETUP
if wait_for "$ubuntu" '.connected and .limits.system == "manage"' 40; then pass "a second server allows changes to its system"; else fail "the second server's limit shows" "$(host "$ubuntu")"; fi
other="$(host "$ubuntu" | jq .id)"
uversion() { docker exec "$ubuntu" dpkg-query -W -f '${Version}' ibramenu-demo; }
# run_ends: waits until the newest patch run has ended, and prints it.
run_ends() {
    for _ in $(seq 480); do
        patch="$(api GET patch-runs | jq -c '.runs[0]')"
        case "$(jq -r .state <<<"$patch")" in running | stopping) sleep 0.25 ;; *) break ;; esac
    done
    echo "$patch"
}
api POST patch-runs "{\"servers\":[
    {\"hostId\":$id,\"packages\":[{\"name\":\"ibramenu-other\",\"version\":\"2.0\"}]},
    {\"hostId\":$other,\"packages\":[{\"name\":\"ibramenu-demo\",\"version\":\"2.0\"}]}]}" >/dev/null
out="$(api POST patch-runs "{\"servers\":[{\"hostId\":$other,\"packages\":[{\"name\":\"ibramenu-demo\",\"version\":\"2.0\"}]}]}")"
if grep -q "already in progress" <<<"$out"; then pass "only one patch run goes at a time"; else fail "a second patch run" "$out"; fi
out="$(run_ends)"
if [ "$(jq -c '[.state, (.steps | map(.state))]' <<<"$out")" = '["failed",["failed","skipped"]]' ]; then
    pass "the run stops at the first server, and the second is marked as not touched"; else fail "the run stops at the first failure" "$out"; fi
check "the reason is the health check, with the service that failed since the update" \
    [ "$(jq -r '.steps[0].detail' <<<"$out")" = "Post-update health check: these services have failed since: broken.service." ]
check "the first server did get its update" [ "$(version ibramenu-other)" = 2.0 ]
check "nothing was installed on the server after it" \
    sh -c "[ '$(uversion)' = 1.0 ] && ! docker exec $ubuntu grep -q 'ibramenu-demo:all 2.0' /var/log/dpkg.log"
check "the list of servers carries the run, for the page" [ "$(api GET hosts | jq -r .patchRun.state)" = failed ]

# A run that passes, with IBRAMENU restarting while the server installs.
api POST patch-runs "{\"servers\":[{\"hostId\":$other,\"packages\":[{\"name\":\"ibramenu-demo\",\"version\":\"2.0\"}]}]}" >/dev/null
for _ in $(seq 80); do [ "$(api GET patch-runs | jq -r '.runs[0].steps[0].state')" = installing ] && break; sleep 0.25; done
check "the next run starts installing" [ "$(api GET patch-runs | jq -r '.runs[0].steps[0].state')" = installing ]
docker restart -t 10 "$server" >/dev/null
web_port="$(docker port "$server" 8090 | head -1 | sed 's/.*://')"
for _ in $(seq 50); do curl -sf --noproxy 127.0.0.1 "http://127.0.0.1:$web_port/api/v1/health" >/dev/null && break; sleep 0.2; done
check "after IBRAMENU restarts in the middle, the run is still under way" [ "$(api GET patch-runs | jq -r '.runs[0].state')" = running ]
out="$(run_ends)"
if [ "$(jq -c '[.state, (.steps | map(.state))]' <<<"$out")" = '["ok",["ok"]]' ] && [ "$(uversion)" = 2.0 ]; then
    pass "the run goes on after the restart and ends with the update installed and the server healthy"; else fail "a run across a restart" "$out"; fi
check "the update was installed once" [ "$(docker exec "$ubuntu" grep -c 'status installed ibramenu-demo:all 2.0' /var/log/dpkg.log)" = 1 ]
check "the health check is named in what the run reports" \
    [ "$(jq -r '.steps[0].detail' <<<"$out")" = "Updates installed. The agent is responding, and no service has failed since." ]
check "the audit log has the run, where it stopped and why" \
    sh -c "docker logs $server 2>&1 | grep audit | grep 'start patch run' | grep -q 'user=ada' &&
        docker logs $server 2>&1 | grep audit | grep 'patch run' | grep -q 'failed: Stopped at $debian'"

section "7. Schedules: a check that only looks, and a patch window that installs by itself"
calls_before="$(docker exec "$debian" grep -c . /var/log/called.log)"
check_id="$(api POST schedules '{"name":"Look","kind":"check","enabled":false,"days":[1],"time":"03:00","zone":"Australia/Sydney","checks":["health","updates"],"allServers":true,"servers":[]}' | jq .id)"
api POST "schedules/$check_id/run" '{}' >/dev/null
# schedule_run_ends ID: waits until that schedule's newest run has ended, and prints it with its report.
schedule_run_ends() {
    local run=""
    for _ in $(seq "${2:-120}"); do
        run="$(api GET schedules | jq -c --argjson id "$1" '.schedules[] | select(.id == $id) | .lastRun')"
        case "$(jq -r '.state // "none"' <<<"$run")" in running | none) sleep 0.5 ;; *) break ;; esac
    done
    api GET "schedule-runs/$(jq -r '.id // 0' <<<"$run")"
}
out="$(schedule_run_ends "$check_id")"
if [ "$(jq -r .state <<<"$out")" = attention ] &&
    jq -e --arg name "$debian" '.report.systems[] | select(.name == $name) | .findings | map(.text) | any(test("service has failed: broken.service"))' <<<"$out" >/dev/null &&
    jq -e --arg name "$ubuntu" '.report.systems[] | select(.name == $name) | .findings | map(.text) | any(. == "No pending updates.")' <<<"$out" >/dev/null; then
    pass "a check run now reports the failed service on one server and no waiting update on the other"; else fail "the check's report" "$out"; fi
check "for that the server was only asked for the list of its services" \
    sh -c "[ \"\$(docker exec $debian sed -n '$((calls_before + 1)),\$p' /var/log/called.log | sort -u)\" = 'systemctl list-units --type=service --all --plain --no-legend --no-pager --full' ]"

# A newer version appears in the Ubuntu server's package source. The server
# does not know of it until it fetches its lists, which the window does itself.
docker exec -i "$ubuntu" sh <<'SETUP' || exit 1
set -e
umask 022
d=/tmp/pkg-3.0
mkdir -p "$d/DEBIAN"
printf 'Package: ibramenu-demo\nVersion: 3.0\nArchitecture: all\nMaintainer: Test <test@example.invalid>\nDescription: test package\n' >"$d/DEBIAN/control"
dpkg-deb --build "$d" /opt/repo/ibramenu-demo_3.0_all.deb >/dev/null
{
    dpkg-deb -f /opt/repo/ibramenu-demo_3.0_all.deb
    echo "Filename: ./ibramenu-demo_3.0_all.deb"
    echo "Size: $(stat -c %s /opt/repo/ibramenu-demo_3.0_all.deb)"
    echo "SHA256: $(sha256sum /opt/repo/ibramenu-demo_3.0_all.deb | cut -d' ' -f1)"
    echo
} >/opt/repo/Packages
SETUP
check "the server does not know of the new version yet" [ "$(api GET "hosts/$other/updates" | jq '.updates | length')" = 0 ]
# The window opens at the next full minute that is at least 20 seconds away, in a zone far from this computer's.
opens="$(TZ=Pacific/Auckland date -d "@$((($(date +%s) + 80) / 60 * 60))" '+%H:%M %w')"
patch="{\"name\":\"Window\",\"kind\":\"patch\",\"enabled\":true,\"days\":[${opens#* }],\"time\":\"${opens% *}\",\"zone\":\"Pacific/Auckland\",\"checks\":[],\"allServers\":false,\"servers\":[$other,$id],\"windowMinutes\":30,\"securityOnly\":false}"
out="$(api POST schedules "$patch")"
window_id="$(jq .id <<<"$out")"
check "a new patch window is saved turned off, even when it asks to be on" [ "$(jq .enabled <<<"$out")" = false ]
if api POST "schedules/$window_id/run" '{}' | grep -q "only installed inside the schedule's window"; then pass "a patch window cannot be run outside its window"; else fail "run a patch window now"; fi
if api POST "schedules/$window_id/enabled" '{"enabled":true,"password":"wrong"}' | grep -q "Incorrect password"; then
    pass "turning it on needs the password"; else fail "turn on a patch window with a wrong password"; fi
check "the password turns it on" [ "$(api POST "schedules/$window_id/enabled" '{"enabled":true,"password":"correct horse battery"}' | jq .enabled)" = true ]
out="$(schedule_run_ends "$window_id" 300)"
if [ "$(jq -r '[.state, .startedBy, .kind] | join(" ")' <<<"$out")" = "ok schedule patch" ] && [ "$(uversion)" = 3.0 ]; then
    pass "when the window opens, the server fetches its lists and the new version is installed, with nobody asking"
else fail "the patch window" "$out $(uversion)"; fi
if jq -e --arg name "$debian" '.report.systems[] | select(.name == $name) | .findings | map(.text) | any(. == "No pending updates.")' <<<"$out" >/dev/null &&
    jq -e --arg name "$ubuntu" '.report.systems[] | select(.name == $name) | .findings | map(.text) | any(. == "Updates installed. The agent is responding, and no service has failed since.")' <<<"$out" >/dev/null; then
    pass "its report says what happened on each server"; else fail "the window's report" "$out"; fi
check "the patch run and the window are in the audit log under the schedule's name" \
    sh -c "docker logs $server 2>&1 | grep audit | grep 'start patch run' | grep -q 'user=\"schedule: Window\"' &&
        docker logs $server 2>&1 | grep audit | grep 'scheduled patch' | grep -q 'ok: Updates installed on 1 server.'"
check "the window is planned again for next week" \
    [ "$(api GET schedules | jq --argjson id "$window_id" '.schedules[] | select(.id == $id) | .nextDue > (now + 6 * 86400)')" = true ]

section "8. The agent updates itself, and goes back if the new one cannot connect"
# The agents in this test were built with the public half of a release key
# that only this test holds. IBRAMENU hands out whatever is in its folder.
served="$work/served/ibramenu-agent-linux-$arch"
serve() { cp "$1" "$served.next" && mv "$served.next" "$served" && { [ -z "${2:-}" ] || cp "$2" "$served.sig"; }; }
update_agent() { api POST "hosts/$id/agent/update" '{}' >/dev/null; job_ends; }
agent_version() { host "$debian" | jq -r .agentVersion; }
refuse "without a signed release, IBRAMENU offers no update" sh -c "curl -s --noproxy 127.0.0.1 -b '$work/cookies' http://127.0.0.1:$web_port/api/v1/hosts | jq -e '.agentPort.releases'"
out="$(update_agent)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "couldn't download the new agent" <<<"$out"; then pass "an update without a signature goes nowhere"; else fail "an update without a signature" "$out"; fi

build_agent 3.0.1 "$work/agent-3.0.1"
go run ./cmd/ibramenu-release keygen "$work/stranger.key" >/dev/null
sign() { cp "$3" "$work/signing" && go run ./cmd/ibramenu-release sign "$1" "$2" "$arch" "$work/signing" && mv "$work/signing.sig" "$4"; }
sign "$work/stranger.key" 3.0.1 "$work/agent-3.0.1" "$work/stranger.sig"
serve "$work/agent-3.0.1" "$work/stranger.sig"
out="$(update_agent)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "not signed by the project's release key" <<<"$out"; then
    pass "a newer agent that someone else signed is refused"; else fail "an agent signed by a stranger" "$out"; fi

sign "$work/release.key" 3.0.1 "$work/agent-3.0.1" "$work/good.sig"
{ cat "$work/agent-3.0.1"; echo tampered; } >"$work/tampered"
serve "$work/tampered" "$work/good.sig"
out="$(update_agent)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "not the one that was signed" <<<"$out"; then
    pass "a program that was changed after it was signed is refused"; else fail "a changed program" "$out"; fi

build_agent 2.9.0 "$work/agent-2.9.0"
sign "$work/release.key" 2.9.0 "$work/agent-2.9.0" "$work/old.sig"
serve "$work/agent-2.9.0" "$work/old.sig"
out="$(update_agent)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "never goes back to an older version" <<<"$out"; then
    pass "a properly signed older release is refused"; else fail "an older release" "$out"; fi
check "after all that the agent is the one it was, and nothing is left behind" \
    sh -c "[ '$(agent_version)' = 3.0.0 ] && ! docker exec $debian test -e $agent.new && docker exec $debian cmp -s $agent /agents-first"

# A release that is signed, and broken: it starts and never reaches IBRAMENU.
printf '#!/bin/sh\n[ "$1" = version ] && echo 3.0.2 && exit 0\nsleep 600\n' >"$work/silent"
sign "$work/release.key" 3.0.2 "$work/silent" "$work/silent.sig"
serve "$work/silent" "$work/silent.sig"
out="$(update_agent)"
if [ "$(jq -r .state <<<"$out")" = ok ] && grep -q "will roll back to 3.0.0 if the new version can't reach IBRAMENU" <<<"$out"; then
    pass "the agent accepts a signed newer release and tries it"; else fail "trying a signed release" "$out"; fi
if wait_for "$debian" '.connected and (.agentNote // "" | test("update to version 3.0.2 .* was rolled back: the new version couldn.t reach IBRAMENU within 8s"))' 60; then
    pass "a new version that stays silent is undone by the watchdog, and the server says so"; else fail "the watchdog undoes a silent version" "$(host "$debian") $(docker exec "$debian" tail -5 /var/log/agent.log)"; fi
status="$(link_status "$debian")"
if [ "$(agent_version)" = 3.0.0 ] && docker exec "$debian" cmp -s $agent /agents-first && ! docker exec "$debian" test -e $agent.new &&
    [ -n "$status" ] && [ "$(awk '/^Uid:/{print $2}' <<<"$status" | head -1)" != 0 ]; then
    pass "the old agent runs again, unchanged, with its network half without rights"; else fail "the old agent after an undone update" "$status"; fi

# A release that is signed, and stops at once.
printf '#!/bin/sh\n[ "$1" = version ] && echo 3.0.3 && exit 0\nexit 1\n' >"$work/crashing"
sign "$work/release.key" 3.0.3 "$work/crashing" "$work/crashing.sig"
serve "$work/crashing" "$work/crashing.sig"
update_agent >/dev/null
if wait_for "$debian" '.connected and (.agentNote // "" | test("3.0.3 .* was rolled back: the new version stopped right after it was started"))' 60; then
    pass "a new version that stops at once is undone too"; else fail "the watchdog undoes a version that stops" "$(host "$debian")"; fi

# The real thing.
serve "$work/agent-3.0.1" "$work/good.sig"
check "IBRAMENU shows which signed release it hands out" [ "$(api GET hosts | jq -r ".agentPort.releases.$arch")" = 3.0.1 ]
out="$(update_agent)"
# The new version is on trial first. Once it has reached IBRAMENU, it is put in place.
for _ in $(seq 240); do docker exec "$debian" test -e $agent.old && ! docker exec "$debian" test -e $agent.new && break; sleep 0.25; done
if [ "$(jq -r .state <<<"$out")" = ok ] && wait_for "$debian" '.connected and .agentVersion == "3.0.1" and (.agentNote // "") == ""' 60; then
    pass "a signed newer release that reaches IBRAMENU takes over"; else fail "updating the agent" "$out $(host "$debian") $(docker exec "$debian" tail -5 /var/log/agent.log)"; fi
if [ "$(docker exec "$debian" $agent version)" = 3.0.1 ] && docker exec "$debian" cmp -s $agent.old /agents-first &&
    [ "$(host "$debian" | jq -r .limits.system)" = manage ]; then
    pass "the new program is in place, the old one is kept beside it, and the limits are as before"
else fail "the new program is in place" "$(docker exec "$debian" ls -la /usr/local/lib/ibramenu-agent)"; fi
status="$(link_status "$debian")"
if [ "$(awk '/^Uid:/{print $2}' <<<"$status" | head -1)" != 0 ] && [ "$(awk '/^CapEff:/{print $2}' <<<"$status" | head -1)" = 0000000000000000 ]; then
    pass "after the update the network half still runs without root or capabilities"; else fail "rights after the update" "$status"; fi
check "the updated agent still answers questions" [ "$(api GET "hosts/$id/services" | jq '.services | length > 0')" = true ]
out="$(update_agent)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "is not newer than 3.0.1" <<<"$out"; then pass "the same release is not installed twice"; else fail "the same release again" "$out"; fi
check "updating the agent is in the audit log" sh -c "docker logs $server 2>&1 | grep audit | grep 'update agent' | grep -q 'result=ok'"

section "9. The server decides, not IBRAMENU"
out="$(op "$debian" '{"op":"shell.run","params":{"cmd":"touch /tmp/owned"}}')"
if [ "$(jq -r .code <<<"$out")" = refused ]; then pass "an operation outside the fixed list is refused"; else fail "an unknown operation" "$out"; fi
out="$(op "$debian" '{"op":"system.info","params":{"path":"/etc/shadow"}}')"
if [ "$(jq -r .code <<<"$out")" = invalid ]; then pass "an operation refuses parameters it does not take"; else fail "extra parameters" "$out"; fi
out="$(op "$debian" '{"op":"system.info","run":"id"}')"
if [ "$(jq -r .code <<<"$out")" = invalid ]; then pass "a request with something unknown in it is refused"; else fail "an unknown part of a request" "$out"; fi
check "the same operations work on the server itself, for a later SSH carrier" \
    sh -c "echo '{\"op\":\"system.info\"}' | docker exec -i $debian $agent op | jq -e '.ok and .data.osId == \"debian\"'"

docker exec "$ubuntu" sh -c 'echo "{\"system\":\"off\",\"services\":\"off\",\"docker\":\"off\"}" >/etc/ibramenu-agent/policy.json'
out="$(op "$ubuntu" '{"op":"system.info"}')"
if [ "$(jq -r .code <<<"$out")" = refused ]; then pass "after root turns the system off in the policy, reading it is refused at once"; else fail "a policy change counts at once" "$out"; fi
if wait_for "$ubuntu" '.connected and .limits.system == "off"' 40; then pass "IBRAMENU shows the new limit without a restart of the agent"; else fail "IBRAMENU shows the new limit" "$(host "$ubuntu")"; fi
check "with services off on the server, IBRAMENU is refused its services" \
    sh -c "curl -s --noproxy 127.0.0.1 -b '$work/cookies' http://127.0.0.1:$web_port/api/v1/hosts/$(host "$ubuntu" | jq .id)/services | grep -q 'The server refused: this host allows'"
docker exec "$ubuntu" sh -c 'chmod 666 /etc/ibramenu-agent/policy.json'
out="$(op "$ubuntu" '{"op":"services.list"}')"
if [ "$(jq -r .code <<<"$out")" = refused ]; then pass "a policy that others than root can change allows nothing"; else fail "an unsafe policy file" "$out"; fi
docker exec "$ubuntu" sh -c 'chmod 644 /etc/ibramenu-agent/policy.json'

# A typing mistake in the file used to look like "everything is off", with no reason.
docker exec "$ubuntu" sh -c 'echo "{\"system\":\"manage\" \"services\":\"manage\"}" >/etc/ibramenu-agent/policy.json'
if wait_for "$ubuntu" '.connected and .limits.services == "off" and ((.policyProblem // "") | test("policy.json"))' 40; then
    pass "a typing mistake in the policy file is shown with its reason, and allows nothing"; else fail "a broken policy file" "$(host "$ubuntu")"; fi
out="$(docker exec "$ubuntu" $agent allow docker=manage 2>&1)"
if grep -q "allow --replace" <<<"$out" && docker exec "$ubuntu" grep -q '"manage" "services"' /etc/ibramenu-agent/policy.json; then
    pass "the command doesn't build on a broken file, and says how to write a new one"; else fail "allow on a broken file" "$out"; fi
check "a new policy replaces the broken one" docker exec "$ubuntu" $agent allow --replace system=off services=off docker=off
if wait_for "$ubuntu" '.connected and (.policyProblem // "") == "" and .limits.system == "off"' 40; then
    pass "and the note clears by itself"; else fail "the note about the policy file clears" "$(host "$ubuntu")"; fi

section "10. Strangers on the agent port"
ip="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$server")"
stranger() { curl -sk --noproxy "$ip" -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d "${2:-{\}}" "https://$ip:8443/agent/v1/$1"; }
check "a call for work without a key gets nothing" [ "$(stranger poll)" = 401 ]
check "an answer without a key is not taken" [ "$(stranger result '{"id":"x","result":{"ok":true}}')" = 401 ]
check "a code without a key adds nothing" [ "$(stranger enrol "{\"code\":\"$(new_code)\"}")" = 401 ]
check "the install script is handed out, and only by the server with the pinned key" \
    sh -c "curl -fsSk --noproxy $ip --pinnedpubkey '$pin' https://$ip:8443/agent/v1/install.sh | head -1 | grep -qx '#!/bin/sh' &&
        ! curl -fsSk --noproxy $ip --pinnedpubkey 'sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=' https://$ip:8443/agent/v1/install.sh"
check "the agent program that is handed out is the one that was built" \
    sh -c "curl -fsSk --noproxy $ip --pinnedpubkey '$pin' https://$ip:8443/agent/v1/agent/$(go env GOARCH) | cmp -s - $work/served/ibramenu-agent-linux-$(go env GOARCH)"
check "the web interface's port does not answer for agents" \
    [ "$(curl -s --noproxy 127.0.0.1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$web_port/agent/v1/install.sh")$(curl -s --noproxy 127.0.0.1 "http://127.0.0.1:$web_port/agent/v1/install.sh" | grep -c '^#!/bin/sh')" = 2000 ]

section "11. Coming back"
docker exec -e agent=$agent "$debian" sh -c 'for p in /proc/[0-9]*; do if tr "\0" " " <$p/cmdline 2>/dev/null | grep -qx "$agent link "; then kill -9 ${p#/proc/}; fi; done'
before="$(host "$debian" | jq .lastSeen)"
sleep 4
if wait_for "$debian" ".connected and .lastSeen > $before" 40 && [ -n "$(link_status "$debian")" ]; then
    pass "the network half is started again after it is killed"; else fail "the network half comes back" "$(docker exec "$debian" tail -5 /var/log/agent.log)"; fi
docker restart -t 10 "$server" >/dev/null
web_port="$(docker port "$server" 8090 | head -1 | sed 's/.*://')"
for _ in $(seq 50); do curl -sf --noproxy 127.0.0.1 "http://127.0.0.1:$web_port/api/v1/health" >/dev/null && break; sleep 0.2; done
check "IBRAMENU stops cleanly while agents are waiting for work" [ "$(docker inspect -f '{{.State.ExitCode}}' "$server")" = 0 ]
check "IBRAMENU has the same key after a restart" [ "$(api GET hosts | jq -r .agentPort.pin)" = "$pin" ]
before="$(date +%s)"
if wait_for "$debian" ".connected and .lastSeen >= $before" 40; then pass "the agents find IBRAMENU again after it restarts"; else fail "agents reconnect after a restart" "$(host "$debian")"; fi

section "12. IBRAMENU moves to another address"
ip="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$server")"
refuse "the command that changes IBRAMENU's address is for root only" as_user "$ubuntu" ibramenu-agent $agent server "https://$ip:8443"
out="$(docker exec "$ubuntu" $agent server "https://$ip:9" 2>&1)"
if grep -q "Nothing was changed" <<<"$out" && docker exec "$ubuntu" grep -q "$server:8443" /var/lib/ibramenu-agent/server.json; then
    pass "an address where IBRAMENU doesn't answer is not saved"; else fail "a wrong new address" "$out"; fi
out="$(docker exec "$ubuntu" $agent server "https://$ip:8443" 2>&1)"
if grep -q "now calls https://$ip:8443" <<<"$out" && [ "$(docker exec "$ubuntu" stat -c '%U %a' /var/lib/ibramenu-agent/server.json)" = "ibramenu-agent 600" ]; then
    pass "the new address is saved, and the file stays the agent's own"; else fail "ibramenu-agent server" "$out"; fi
# No systemd here: the root half starts the network half again, which reads the address.
docker exec -e agent=$agent "$ubuntu" sh -c 'for p in /proc/[0-9]*; do if tr "\0" " " <$p/cmdline 2>/dev/null | grep -qx "$agent link "; then kill -9 ${p#/proc/}; fi; done'
# It says "connected" once its first call has ended, which takes up to 25 seconds when there is no work.
before="$(date +%s)"
for _ in $(seq 160); do docker exec "$ubuntu" grep -q "connected to https://$ip:8443" /var/log/agent.log && break; sleep 0.25; done
if docker exec "$ubuntu" grep -q "connected to https://$ip:8443" /var/log/agent.log && wait_for "$ubuntu" ".connected and .lastSeen >= $before" 40 &&
    [ "$(api GET hosts | jq '.hosts | length')" = 2 ]; then
    pass "the same server is back at the new address, with nothing removed or added"; else fail "the server at the new address" "$(docker exec "$ubuntu" tail -5 /var/log/agent.log)"; fi

section "13. Removing a server"
id="$(host "$debian" | jq .id)"
api DELETE "hosts/$id" >/dev/null
check "the server is gone from the list" [ -z "$(host "$debian")" ]
for _ in $(seq 160); do docker exec "$debian" grep -q "does not accept this host" /var/log/agent.log && break; sleep 0.25; done
check "its agent is no longer served" docker exec "$debian" grep -q "does not accept this host (401" /var/log/agent.log
check "the other server is still connected" [ "$(host "$ubuntu" | jq .connected)" = true ]
refuse "no key, code or password is in IBRAMENU's log" \
    sh -c "docker logs $server 2>&1 | grep -q -e '$code' -e 'correct horse' -e 'PRIVATE KEY'"

echo
if [ "$fails" = 0 ]; then
    echo "ok    all $checks checks of the agent passed"
else
    echo "FAIL  $fails of $checks checks failed"
    docker logs "$server" 2>&1 | tail -20
    docker exec "$debian" tail -20 /var/log/agent.log
    exit 1
fi
