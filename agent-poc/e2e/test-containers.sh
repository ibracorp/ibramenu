#!/usr/bin/env bash
# Tries to break the agent proof of concept in disposable containers.
#
# It starts a stand-in server and two "hosts" (Debian and Ubuntu), enrols
# an agent on each, and then plays a server that has been taken over, a
# network attacker, and an attacker inside the agent's network half.
#
# Needs Docker, Go and jq. Touches nothing outside its own containers and a
# temporary folder. Use: e2e/test-containers.sh
set -u
cd "$(dirname "$0")/.."

RUN=agentpoc-$$
WORK=$(mktemp -d)
chmod 755 "$WORK"
NET=$RUN
SERVER=$RUN-server
DEB=$RUN-debian
UBU=$RUN-ubuntu
VICTIM=$RUN-victim
fails=0
checks=0

cleanup() {
	docker rm -f "$SERVER" "$DEB" "$UBU" "$VICTIM" >/dev/null 2>&1
	docker network rm "$NET" >/dev/null 2>&1
	rm -rf "$WORK"
}
trap cleanup EXIT

pass() { checks=$((checks + 1)); echo "  PASS  $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -n "${2:-}" ] && echo "        $2"; }
# check "what" command...: passes when the command succeeds.
check() { local what=$1; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi; }
# refuse "what" command...: passes when the command fails.
refuse() { local what=$1; shift; if "$@" >/dev/null 2>&1; then fail "$what"; else pass "$what"; fi; }
section() { echo; echo "$1"; }

ctl() { docker exec "$SERVER" /poc/poc-server ctl --data /data "$@"; }
new_code() { ctl POST /codes | jq -r .code; }
# as_agent HOST command...: runs as the agent's unprivileged user.
as_agent() { local h=$1; shift; docker exec -i "$h" setpriv --reuid ibramenu-agent --regid ibramenu-agent --clear-groups "$@"; }

# job AGENT OP [PARAMS] [WAIT]: sends a request and prints the finished job,
# or the unfinished one after WAIT seconds.
job() {
	local body id out i
	body=$(jq -nc --arg a "$1" --arg op "$2" --argjson p "${3:-null}" '{agent:$a,request:{op:$op,params:$p}}')
	id=$(ctl POST /jobs "$body" | jq -r .id)
	for i in $(seq 1 $(( ${4:-30} * 4 ))); do
		out=$(ctl GET "/jobs/$id")
		[ "$(jq -r .state <<<"$out")" = done ] && break
		sleep 0.25
	done
	echo "$out"
}
ok() { [ "$(jq -r '.result.ok' <<<"$1")" = true ]; }
# code_is JOB CODE: the request was answered with this refusal code.
code_is() { [ "$(jq -r '.result.code' <<<"$1")" = "$2" ]; }
agent_field() { ctl GET /agents | jq -r --arg id "$1" --arg f "$2" '.[$id][$f]'; }

section "Building"
go build -o "$WORK/bin/poc-server" ./cmd/poc-server || exit 1
go build -o "$WORK/bin/poc-sign" ./cmd/poc-sign || exit 1
mkdir -p "$WORK/keys" "$WORK/attacker" "$WORK/data/releases"
"$WORK/bin/poc-sign" keygen "$WORK/keys"
"$WORK/bin/poc-sign" keygen "$WORK/attacker"
PUB=$(cat "$WORK/keys/release.pub")
for v in 0.1.0 0.2.0 0.4.0; do
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$v -X main.releaseKey=$PUB" \
		-o "$WORK/bin/ibramenu-agent-$v" ./cmd/ibramenu-agent || exit 1
done
# Releases the server will offer: a good one, an old one, one that cannot
# start, and one signed by someone who is not the project.
"$WORK/bin/poc-sign" sign "$WORK/keys/release.key" "$WORK/bin/ibramenu-agent-0.2.0" 0.2.0 "$WORK/data/releases"
"$WORK/bin/poc-sign" sign "$WORK/keys/release.key" "$WORK/bin/ibramenu-agent-0.1.0" 0.1.0 "$WORK/data/releases"
printf '#!/bin/sh\nexit 1\n' > "$WORK/broken"
"$WORK/bin/poc-sign" sign "$WORK/keys/release.key" "$WORK/broken" 0.3.0 "$WORK/data/releases"
"$WORK/bin/poc-sign" sign "$WORK/attacker/release.key" "$WORK/bin/ibramenu-agent-0.4.0" 0.4.0 "$WORK/data/releases"
chmod -R a+rX "$WORK"

section "Starting a server, a Debian host, an Ubuntu host and a container to manage"
docker network create "$NET" >/dev/null || exit 1
docker run -d --name "$SERVER" --network "$NET" -p 127.0.0.1::8443 \
	-v "$WORK/bin:/poc:ro" -v "$WORK/data:/data" debian:bookworm-slim \
	/poc/poc-server serve --data /data --listen :8443 --poll-wait 5s >/dev/null || exit 1
for h in "$DEB:debian:bookworm-slim" "$UBU:ubuntu:24.04"; do
	docker run -d --name "${h%%:*}" --hostname "${h%%:*}" --network "$NET" \
		-v "$WORK/bin:/poc:ro" -v "$PWD/e2e/host-setup.sh:/host-setup.sh:ro" \
		-v /var/run/docker.sock:/var/run/docker.sock "${h#*:}" sleep infinity >/dev/null || exit 1
	docker exec "${h%%:*}" /host-setup.sh || { echo "host setup failed"; exit 1; }
done
docker run -d --name "$VICTIM" -e DB_PASSWORD=hunter2 alpine:3 sleep 1d >/dev/null || exit 1
sleep 1
PIN=$(docker exec "$SERVER" /poc/poc-server pin --data /data)
URL=https://$SERVER:8443
PORT=$(docker port "$SERVER" 8443 | head -1 | sed 's/.*://')
echo "  server key fingerprint: $PIN"

section "1. Joining: a single-use code and a pinned server key"
check "an installer that pins the server's key can reach the agent port" \
	curl -fsSk --noproxy 127.0.0.1 --pinnedpubkey "$PIN" "https://127.0.0.1:$PORT/agent/v1/hello"
refuse "the same installer refuses a server with another key" \
	curl -fsSk --noproxy 127.0.0.1 --pinnedpubkey "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" "https://127.0.0.1:$PORT/agent/v1/hello"

CODE=$(new_code)
out=$(docker exec "$DEB" ibramenu-agent enrol --server "$URL" --pin "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" --code "$CODE" 2>&1)
if grep -q "pinned fingerprint" <<<"$out"; then pass "the agent refuses to enrol with a server whose key is not the pinned one"; else fail "the agent refuses a server with the wrong key" "$out"; fi
refuse "a wrong code is refused" docker exec "$DEB" ibramenu-agent enrol --server "$URL" --pin "$PIN" --code WRONGCODE
check "Debian host enrols with the code (maintenance, one service, Docker)" \
	docker exec "$DEB" ibramenu-agent enrol --server "$URL" --pin "$PIN" --code "$CODE" \
	--level maintenance --service demo.service --docker
refuse "the same code is refused a second time" docker exec "$UBU" ibramenu-agent enrol --server "$URL" --pin "$PIN" --code "$CODE"
check "Ubuntu host enrols with a new code (read-only, the default)" \
	docker exec "$UBU" ibramenu-agent enrol --server "$URL" --pin "$PIN" --code "$(new_code)"
refuse "the code is not in the server's saved state, only its hash" grep -q "$CODE" "$WORK/data/state.json"

for h in "$DEB" "$UBU"; do
	docker exec -d "$h" sh -c 'ibramenu-agent run >>/var/log/agent.log 2>&1'
done
sleep 2
A=$(ctl GET /agents | jq -r --arg n "$DEB" '.[] | select(.name==$n) | .id')
B=$(ctl GET /agents | jq -r --arg n "$UBU" '.[] | select(.name==$n) | .id')
[ -n "$A" ] && [ -n "$B" ] || { echo "agents did not enrol"; docker logs "$SERVER"; exit 1; }

section "2. The agent's own rights on the host"
for h in "$DEB" "$UBU"; do
	st=$(docker exec "$h" sh -c 'for p in /proc/[0-9]*; do if tr "\0" " " < $p/cmdline 2>/dev/null | grep -q "ibramenu-agent link"; then cat $p/status; fi; done')
	uid=$(awk '/^Uid:/{print $2}' <<<"$st" | head -1)
	cap=$(awk '/^CapEff:/{print $2}' <<<"$st" | head -1)
	if [ -n "$uid" ] && [ "$uid" != 0 ] && [ "$cap" = 0000000000000000 ]; then
		pass "$h: the half that talks to the network runs without root and without capabilities"
	else fail "$h: the network half is unprivileged" "uid=$uid cap=$cap"; fi
done
mem=$(docker exec "$DEB" sh -c 'for p in /proc/[0-9]*; do if tr "\0" " " < $p/cmdline 2>/dev/null | grep -q "ibramenu-agent"; then awk "/^VmRSS:/{print \$2}" $p/status; fi; done' | awk "{s+=\$1} END {print s}")
echo "  INFO  memory in use by both halves of the agent: ${mem:-?} kB"
refuse "the network half cannot open the Docker socket" as_agent "$DEB" sh -c ': </var/run/docker.sock && test -w /var/run/docker.sock'
refuse "the network half cannot change the host's policy" as_agent "$DEB" sh -c 'echo x >> /etc/ibramenu-agent/policy.json'
refuse "the network half cannot replace the agent program" as_agent "$DEB" sh -c 'echo x >> /usr/local/lib/ibramenu-agent/ibramenu-agent || touch /usr/local/lib/ibramenu-agent/x'
out=$(docker exec -i "$DEB" setpriv --reuid nobody --regid nogroup --clear-groups ibramenu-agent ask <<<'{"op":"system.info"}')
if ! ok "{\"result\":$out}"; then pass "another user on the host cannot talk to the root helper"; else fail "another user is kept from the root helper" "$out"; fi
refuse "another user on the host cannot read the agent's key" docker exec "$DEB" setpriv --reuid nobody --regid nogroup --clear-groups cat /var/lib/ibramenu-agent/agent.key

section "3. A fixed list of operations, limited by the host"
r=$(job "$B" updates.list)
if ok "$r" && [ "$(jq -r '.result.data.updates[] | select(.name=="ibramenu-demo") | .current+" "+.new' <<<"$r")" = "1.0 2.0" ]; then
	pass "read-only Ubuntu host lists its updates (ibramenu-demo 1.0 to 2.0)"; else fail "read-only host lists updates" "$r"; fi
r=$(job "$A" updates.list); if ok "$r"; then pass "Debian host lists its updates"; else fail "Debian host lists updates" "$r"; fi

r=$(job "$B" service.restart '{"unit":"demo.service"}')
if code_is "$r" refused; then pass "read-only host refuses to restart a service"; else fail "read-only host refuses a restart" "$r"; fi
r=$(job "$B" updates.install '{"packages":[{"name":"ibramenu-demo","version":"2.0"}]}')
if code_is "$r" refused; then pass "read-only host refuses to install updates"; else fail "read-only host refuses an install" "$r"; fi
check "nothing was run or installed on the read-only host" docker exec "$UBU" sh -c '! test -s /var/log/systemctl.log && dpkg-query -W -f "\${Version}" ibramenu-demo | grep -qx 1.0'

r=$(job "$A" service.restart '{"unit":"demo.service"}')
if ok "$r" && [ "$(docker exec "$DEB" cat /var/log/systemctl.log)" = "restart -- demo.service" ]; then
	pass "maintenance host restarts its one approved service, with exactly that command"; else fail "maintenance host restarts the approved service" "$r"; fi
r=$(job "$A" service.restart '{"unit":"ssh.service"}')
if code_is "$r" refused; then pass "a service that is not on the host's list is refused"; else fail "unlisted service refused" "$r"; fi
r=$(job "$A" service.restart '{"unit":"demo.service; touch /tmp/pwned"}')
if code_is "$r" invalid; then pass "a shell command hidden in a service name is refused"; else fail "shell injection refused" "$r"; fi
r=$(job "$A" shell.run '{"cmd":"touch /tmp/pwned"}')
if code_is "$r" refused; then pass "an operation outside the fixed list is refused"; else fail "unknown operation refused" "$r"; fi
r=$(job "$A" compose.deploy '{}')
if code_is "$r" refused; then pass "a Compose deployment is refused below full control"; else fail "compose refused below full" "$r"; fi
r=$(job "$A" updates.install '{"packages":[{"name":"ibramenu-demo","version":"9.9"}]}')
if code_is "$r" refused; then pass "an update to a version nobody approved is refused"; else fail "unapproved version refused" "$r"; fi
r=$(job "$A" updates.install '{"packages":[{"name":"ibramenu-demo","version":"2.0"}]}')
if ok "$r" && [ "$(docker exec "$DEB" dpkg-query -W -f '${Version}' ibramenu-demo)" = 2.0 ]; then
	pass "maintenance host installs the approved version"; else fail "maintenance host installs the approved update" "$r"; fi
check "only the one approved restart ran, and no injected command" docker exec "$DEB" sh -c '[ "$(wc -l < /var/log/systemctl.log)" = 1 ] && ! test -e /tmp/pwned'

section "4. The server cannot raise the limit set on the host"
r=$(job "$B" policy.set '{"level":"full"}')
if code_is "$r" refused && [ "$(docker exec "$UBU" jq -r .level /etc/ibramenu-agent/policy.json 2>/dev/null || docker exec "$UBU" grep -o '"level": "[a-z-]*"' /etc/ibramenu-agent/policy.json)" != "" ] \
	&& docker exec "$UBU" grep -q '"level": "read-only"' /etc/ibramenu-agent/policy.json; then
	pass "a request to raise the level is refused and the policy file is unchanged"; else fail "level cannot be raised by request" "$r"; fi
out=$(as_agent "$UBU" ibramenu-agent ask <<<'{"op":"service.restart","params":{"unit":"demo.service"}}')
if code_is "{\"result\":$out}" refused; then pass "an attacker inside the network half gets the same refusal from the root helper"; else fail "taken-over network half is still limited" "$out"; fi
big=$(head -c 100000 /dev/zero | tr '\0' a)
out=$(as_agent "$UBU" ibramenu-agent ask <<<"{\"op\":\"service.restart\",\"params\":{\"unit\":\"$big\"}}")
if code_is "{\"result\":$out}" invalid; then pass "an oversized request to the root helper is refused"; else fail "oversized request refused" "$out"; fi
check "root on the host raises the level by editing the file" docker exec "$UBU" sh -c 'printf "{\"level\":\"maintenance\",\"services\":[\"demo.service\"],\"docker\":false,\"self_update\":true}\n" > /etc/ibramenu-agent/policy.json'
r=$(job "$B" service.restart '{"unit":"demo.service"}')
if ok "$r"; then pass "the new level applies at once, without a restart or the server's say"; else fail "host-side change applies" "$r"; fi
[ "$(agent_field "$B" level)" = maintenance ] && pass "the server shows the level the host reports" || fail "server shows the reported level"
docker exec "$UBU" chmod 666 /etc/ibramenu-agent/policy.json
r=$(job "$B" updates.list)
if code_is "$r" refused; then pass "a policy file that others could have changed allows nothing"; else fail "untrusted policy file allows nothing" "$r"; fi
docker exec "$UBU" chmod 644 /etc/ibramenu-agent/policy.json

section "5. Docker without exposing its socket"
r=$(job "$A" docker.containers.list)
VID=$(docker inspect -f '{{.Id}}' "$VICTIM")
if ok "$r" && jq -e --arg id "$VID" '.result.data[] | select(.id==$id)' <<<"$r" >/dev/null; then pass "the Debian host lists its containers"; else fail "containers are listed" "$r"; fi
if ! grep -q hunter2 <<<"$r"; then pass "container passwords are not in the list"; else fail "container passwords stay on the host"; fi
before=$(docker inspect -f '{{.State.StartedAt}}' "$VICTIM")
r=$(job "$A" docker.container.restart "{\"id\":\"${VID:0:12}\"}" 40)
if ok "$r" && [ "$(docker inspect -f '{{.State.StartedAt}}' "$VICTIM")" != "$before" ]; then pass "it restarts one container by ID"; else fail "a container is restarted" "$r"; fi
r=$(job "$A" docker.container.restart '{"id":"../../v1.41/images/json"}')
if code_is "$r" invalid; then pass "a Docker API path in place of an ID is refused"; else fail "Docker path injection refused" "$r"; fi
r=$(job "$A" docker.exec '{"id":"x","cmd":["sh"]}')
if code_is "$r" refused; then pass "running a command inside a container is not on the list"; else fail "docker exec is not offered" "$r"; fi
r=$(job "$B" docker.containers.list)
if code_is "$r" refused; then pass "a host with Docker management off refuses, although the socket is there"; else fail "Docker off is respected" "$r"; fi

section "6. The same checks without the agent (what an SSH carrier would call)"
out=$(docker exec -i "$UBU" ibramenu-agent op <<<'{"op":"updates.list"}')
if ok "{\"result\":$out}"; then pass "a request given directly on the host is answered"; else fail "direct request answered" "$out"; fi
out=$(docker exec -i "$UBU" ibramenu-agent op <<<'{"op":"service.restart","params":{"unit":"ssh.service"}}')
if code_is "{\"result\":$out}" refused; then pass "and it is held to the same policy file"; else fail "direct request held to policy" "$out"; fi

section "7. Recovery"
docker exec "$DEB" sh -c 'for p in /proc/[0-9]*; do if tr "\0" " " < $p/cmdline 2>/dev/null | grep -q "ibramenu-agent link"; then kill -9 ${p#/proc/}; fi; done'
r=$(job "$A" system.info)
if ok "$r"; then pass "the network half is started again after it is killed"; else fail "network half restarts" "$r"; fi
docker network disconnect "$NET" "$DEB"
body=$(jq -nc --arg a "$A" '{agent:$a,request:{op:"system.info"}}')
queued=$(ctl POST /jobs "$body" | jq -r .id)
sleep 6
docker network connect "$NET" "$DEB"
for i in $(seq 1 120); do [ "$(ctl GET "/jobs/$queued" | jq -r .state)" = done ] && break; sleep 0.25; done
[ "$(ctl GET "/jobs/$queued" | jq -r .state)" = done ] && pass "a request queued while the host was cut off runs once the connection is back" || fail "recovers from a lost connection"
docker stop -t 1 "$SERVER" >/dev/null
sleep 3
docker start "$SERVER" >/dev/null
sleep 1
r=$(job "$A" system.info null 40)
if ok "$r" && [ "$(agent_field "$B" revoked)" = false ]; then pass "after a server restart the agents are still known and answer"; else fail "recovers from a server restart" "$r"; fi

section "8. Updating the agent itself"
r=$(job "$A" agent.update '{"version":"0.4.0"}')
if grep -q "not signed by the project" <<<"$r"; then pass "a release signed by someone else (a taken-over server) is refused"; else fail "foreign-signed release refused" "$r"; fi
r=$(job "$A" agent.update '{"version":"0.2.0"}')
sleep 4
if ok "$r" && [ "$(docker exec "$DEB" ibramenu-agent version)" = 0.2.0 ]; then pass "a release signed by the project is installed"; else fail "signed release installed" "$r"; fi
r=$(job "$A" system.info null 40)
if ok "$r" && [ "$(agent_field "$A" version)" = 0.2.0 ]; then pass "the agent comes back on the new version and answers"; else fail "agent returns on the new version" "$r"; fi
r=$(job "$A" agent.update '{"version":"0.1.0"}')
if grep -q "not newer" <<<"$r"; then pass "going back to an older, genuinely signed release is refused"; else fail "downgrade refused" "$r"; fi
r=$(job "$A" agent.update '{"version":"0.3.0"}')
if grep -q "did not pass its start-up check" <<<"$r"; then pass "a signed release that cannot start is not installed"; else fail "broken release not installed" "$r"; fi
r=$(job "$A" system.info)
if ok "$r" && [ "$(docker exec "$DEB" ibramenu-agent version)" = 0.2.0 ]; then pass "after the failed update the agent still runs the old version"; else fail "agent survives a failed update" "$r"; fi

section "9. Revoking one agent"
ctl POST "/agents/$A/revoke" >/dev/null
r=$(job "$A" system.info '' 8)
if [ "$(jq -r .state <<<"$r")" = queued ]; then pass "a revoked agent is given no more requests"; else fail "revoked agent is refused" "$r"; fi
check "the revoked agent is told why" docker exec "$DEB" grep -q "403 Forbidden" /var/log/agent.log
r=$(job "$B" system.info)
if ok "$r"; then pass "the other agent is not affected"; else fail "other agent unaffected" "$r"; fi

echo
if [ "$fails" = 0 ]; then
	echo "All $checks checks passed."
else
	echo "$fails of $checks checks FAILED."
	echo "--- Debian host agent log"; docker exec "$DEB" tail -30 /var/log/agent.log
	echo "--- Ubuntu host agent log"; docker exec "$UBU" tail -30 /var/log/agent.log
	echo "--- server log"; docker logs --tail 20 "$SERVER"
	exit 1
fi
