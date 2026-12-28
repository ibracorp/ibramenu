#!/usr/bin/env bash
# Tries the agent on a real Linux machine with the real systemd and apt.
#
# The container test cannot do this part, because its containers have no
# systemd. This script installs a user, a service and files as root, so it
# only runs on a machine that is thrown away afterwards, such as a GitHub
# runner. It refuses to start unless AGENTPOC_DISPOSABLE_VM=yes is set.
#
# Needs Go, jq, sudo and systemd. Use: AGENTPOC_DISPOSABLE_VM=yes e2e/test-vm.sh
set -u
cd "$(dirname "$0")/.."

if [ "${AGENTPOC_DISPOSABLE_VM:-}" != yes ]; then
	echo "This changes the machine it runs on. Set AGENTPOC_DISPOSABLE_VM=yes on a throwaway machine only."
	exit 2
fi

WORK=$(mktemp -d)
chmod 755 "$WORK"
LIB=/usr/local/lib/ibramenu-agent
PORT=18443
fails=0
checks=0

cleanup() {
	sudo systemctl disable --now ibramenu-agent.service agentpoc-demo.service >/dev/null 2>&1
	sudo rm -rf /etc/systemd/system/ibramenu-agent.service /etc/systemd/system/agentpoc-demo.service \
		"$LIB" /etc/ibramenu-agent /var/lib/ibramenu-agent /run/ibramenu-agent
	sudo systemctl daemon-reload
	sudo userdel ibramenu-agent >/dev/null 2>&1
	[ -n "${SERVER_PID:-}" ] && kill "$SERVER_PID" 2>/dev/null
	rm -rf "$WORK"
}
trap cleanup EXIT

pass() { checks=$((checks + 1)); echo "  PASS  $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -n "${2:-}" ] && echo "        $2"; }
ctl() { "$WORK/bin/poc-server" ctl --data "$WORK/data" "$@"; }
job() {
	local body id out i
	body=$(jq -nc --arg a "$1" --arg op "$2" --argjson p "${3:-null}" '{agent:$a,request:{op:$op,params:$p}}')
	id=$(ctl POST /jobs "$body" | jq -r .id)
	for i in $(seq 1 $(( ${4:-60} * 4 ))); do
		out=$(ctl GET "/jobs/$id")
		[ "$(jq -r .state <<<"$out")" = done ] && break
		sleep 0.25
	done
	echo "$out"
}
ok() { [ "$(jq -r '.result.ok' <<<"$1")" = true ]; }
code_is() { [ "$(jq -r '.result.code' <<<"$1")" = "$2" ]; }
main_pid() { systemctl show -p MainPID --value "$1"; }

echo "Building and installing on $(. /etc/os-release && echo "$PRETTY_NAME"), systemd $(systemctl --version | head -1 | awk '{print $2}')"
go build -o "$WORK/bin/poc-server" ./cmd/poc-server || exit 1
go build -o "$WORK/bin/poc-sign" ./cmd/poc-sign || exit 1
mkdir -p "$WORK/keys" "$WORK/data/releases"
"$WORK/bin/poc-sign" keygen "$WORK/keys"
PUB=$(cat "$WORK/keys/release.pub")
for v in 0.1.0 0.2.0; do
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$v -X main.releaseKey=$PUB" \
		-o "$WORK/bin/ibramenu-agent-$v" ./cmd/ibramenu-agent || exit 1
done
"$WORK/bin/poc-sign" sign "$WORK/keys/release.key" "$WORK/bin/ibramenu-agent-0.2.0" 0.2.0 "$WORK/data/releases"

"$WORK/bin/poc-server" serve --data "$WORK/data" --listen "127.0.0.1:$PORT" --poll-wait 5s 2>"$WORK/server.log" &
SERVER_PID=$!
sleep 1
PIN=$("$WORK/bin/poc-server" pin --data "$WORK/data")

sudo useradd --system --no-create-home --shell /usr/sbin/nologin ibramenu-agent || exit 1
sudo install -d -m 755 "$LIB"
sudo install -m 755 "$WORK/bin/ibramenu-agent-0.1.0" "$LIB/ibramenu-agent"
sudo tee /etc/systemd/system/agentpoc-demo.service >/dev/null <<UNIT
[Unit]
Description=Demo service for the IBRAMENU agent proof of concept
[Service]
ExecStart=/bin/sleep infinity
UNIT
sudo tee /etc/systemd/system/ibramenu-agent.service >/dev/null <<UNIT
[Unit]
Description=IBRAMENU agent (proof of concept)
After=network-online.target
[Service]
ExecStart=$LIB/ibramenu-agent run
Restart=always
RestartSec=1
[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl daemon-reload
sudo systemctl start agentpoc-demo.service

echo
echo "Real systemd and apt"
if sudo "$LIB/ibramenu-agent" enrol --server "https://127.0.0.1:$PORT" --pin "$PIN" \
	--code "$(ctl POST /codes | jq -r .code)" --level maintenance --service agentpoc-demo.service; then
	pass "the agent enrols"; else fail "the agent enrols"; fi
sudo systemctl start ibramenu-agent.service
sleep 2
A=$(ctl GET /agents | jq -r 'keys[0]')

link_pid=$(pgrep -f "ibramenu-agent link" | head -1)
if [ -n "$link_pid" ] && [ "$(awk '/^Uid:/{print $2}' "/proc/$link_pid/status")" != 0 ] \
	&& [ "$(awk '/^CapEff:/{print $2}' "/proc/$link_pid/status")" = 0000000000000000 ]; then
	pass "under systemd the network half runs without root and without capabilities"
else fail "the network half is unprivileged under systemd" "pid=$link_pid"; fi

r=$(job "$A" updates.list)
if ok "$r"; then pass "it lists updates from the machine's real package sources ($(jq '.result.data.updates | length' <<<"$r") waiting)"; else fail "real updates are listed" "$r"; fi

before=$(main_pid agentpoc-demo.service)
r=$(job "$A" service.restart '{"unit":"agentpoc-demo.service"}')
after=$(main_pid agentpoc-demo.service)
if ok "$r" && [ "$after" != 0 ] && [ "$after" != "$before" ]; then pass "systemd really restarts the approved service"; else fail "the approved service is restarted" "$r before=$before after=$after"; fi

target=$(systemctl list-units --type=service --state=running --no-legend | awk '{print $1}' | grep -v -e ibramenu -e agentpoc | head -1)
before=$(main_pid "$target")
r=$(job "$A" service.restart "{\"unit\":\"$target\"}")
if code_is "$r" refused && [ "$(main_pid "$target")" = "$before" ]; then pass "a running service that is not on the list ($target) is left alone"; else fail "unlisted service is left alone" "$r"; fi

sudo kill -9 "$(pgrep -f "ibramenu-agent link" | head -1)"
r=$(job "$A" system.info)
if ok "$r"; then pass "the network half comes back after it is killed"; else fail "network half restarts" "$r"; fi
sudo systemctl kill -s KILL ibramenu-agent.service
r=$(job "$A" system.info)
if ok "$r"; then pass "systemd starts the whole agent again after it is killed"; else fail "agent restarts under systemd" "$r"; fi

r=$(job "$A" agent.update '{"version":"0.2.0"}')
sleep 4
r2=$(job "$A" system.info)
if ok "$r" && ok "$r2" && [ "$("$LIB/ibramenu-agent" version)" = 0.2.0 ] && [ "$(ctl GET /agents | jq -r --arg id "$A" '.[$id].version')" = 0.2.0 ] \
	&& systemctl is-active --quiet ibramenu-agent.service; then
	pass "a signed update is installed and the service keeps running on the new version"
else fail "signed update under systemd" "$r $r2"; fi

echo
if [ "$fails" = 0 ]; then
	echo "All $checks checks passed."
else
	echo "$fails of $checks checks FAILED."
	sudo journalctl -u ibramenu-agent.service --no-pager | tail -40
	cat "$WORK/server.log"
	exit 1
fi
