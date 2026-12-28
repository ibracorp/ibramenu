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
mkdir "$work/data"
chmod 777 "$work/data"
docker network create "$run" >/dev/null || exit 1
docker run -d --name "$server" --network "$run" -p 127.0.0.1::8090 -v "$PWD/bin:/app:ro" -v "$work/data:/data" \
    -e IBRAMENU_LISTEN=0.0.0.0:8090 -e IBRAMENU_DATA_DIR=/data debian:bookworm-slim /app/ibramenu >/dev/null || exit 1
for h in "$debian=debian:bookworm-slim" "$ubuntu=ubuntu:24.04"; do
    docker run -d --name "${h%%=*}" --hostname "${h%%=*}" --network "$run" -v "$PWD/bin/agents:/agents:ro" "${h#*=}" sleep infinity >/dev/null || exit 1
    # What the install script does on a real server, without systemd.
    docker exec "${h%%=*}" sh -c "umask 022 && mkdir -p /usr/local/lib/ibramenu-agent &&
        cp /agents/ibramenu-agent-linux-$(go env GOARCH) $agent &&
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

for h in "$debian" "$ubuntu"; do docker exec -d "$h" sh -c "$agent run >>/var/log/agent.log 2>&1"; done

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
    sh -c "curl -s --noproxy 127.0.0.1 -b '$work/cookies' 'http://127.0.0.1:$web_port/api/v1/hosts/$id/services/--file=%2Fetc%2Fshadow/log' | grep -q 'not the name of a service'"
out="$(docker exec -i "$debian" $agent op <<<'{"op":"service.logs","params":{"unit":"nginx.service; touch /tmp/owned","lines":5}}')"
if [ "$(jq -r .code <<<"$out")" = invalid ]; then pass "the agent refuses a command hidden in a service name"; else fail "a command in a service name" "$out"; fi
check "the server ran exactly two commands for all of that, and none through a shell" \
    [ "$(docker exec "$debian" sh -c 'cat /var/log/called.log; ls /tmp/owned 2>/dev/null')" = "systemctl list-units --type=service --all --plain --no-legend --no-pager --full
journalctl --unit=nginx.service --lines=50 --no-pager --quiet --output=short-iso" ]

section "5. The server decides, not IBRAMENU"
op() { docker exec -i "$1" $agent op <<<"$2"; }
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
out="$(op "$ubuntu" '{"op":"agent.info"}')"
if [ "$(jq -r .code <<<"$out")" = refused ]; then pass "a policy that others than root can change allows nothing"; else fail "an unsafe policy file" "$out"; fi
docker exec "$ubuntu" sh -c 'chmod 644 /etc/ibramenu-agent/policy.json'

section "6. Strangers on the agent port"
ip="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$server")"
stranger() { curl -sk --noproxy "$ip" -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d "${2:-{\}}" "https://$ip:8443/agent/v1/$1"; }
check "a call for work without a key gets nothing" [ "$(stranger poll)" = 401 ]
check "an answer without a key is not taken" [ "$(stranger result '{"id":"x","result":{"ok":true}}')" = 401 ]
check "a code without a key adds nothing" [ "$(stranger enrol "{\"code\":\"$(new_code)\"}")" = 401 ]
check "the install script is handed out, and only by the server with the pinned key" \
    sh -c "curl -fsSk --noproxy $ip --pinnedpubkey '$pin' https://$ip:8443/agent/v1/install.sh | head -1 | grep -qx '#!/bin/sh' &&
        ! curl -fsSk --noproxy $ip --pinnedpubkey 'sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=' https://$ip:8443/agent/v1/install.sh"
check "the agent program that is handed out is the one that was built" \
    sh -c "curl -fsSk --noproxy $ip --pinnedpubkey '$pin' https://$ip:8443/agent/v1/agent/$(go env GOARCH) | cmp -s - bin/agents/ibramenu-agent-linux-$(go env GOARCH)"
check "the web interface's port does not answer for agents" \
    [ "$(curl -s --noproxy 127.0.0.1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$web_port/agent/v1/install.sh")$(curl -s --noproxy 127.0.0.1 "http://127.0.0.1:$web_port/agent/v1/install.sh" | grep -c '^#!/bin/sh')" = 2000 ]

section "7. Coming back"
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

section "8. Removing a server"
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
