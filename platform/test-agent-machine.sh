#!/bin/bash
# Runs the real install command for the agent on THIS machine, with the real
# systemd, against an IBRAMENU started from bin/. It creates a user and a
# service as root and removes them again at the end.
#
# Only for a throwaway machine, such as GitHub's. It refuses to start unless
# IBRAMENU_THROWAWAY_MACHINE=yes is set. Needs sudo, curl and jq.
# Build first with: make build
set -u
cd "$(dirname "${BASH_SOURCE[0]}")"
[ "${IBRAMENU_THROWAWAY_MACHINE:-}" = yes ] || { echo "This changes the machine it runs on. Set IBRAMENU_THROWAWAY_MACHINE=yes on a throwaway machine."; exit 1; }
[ -d /run/systemd/system ] || { echo "this machine does not use systemd"; exit 1; }
[ -x bin/ibramenu ] || { echo "run 'make build' first"; exit 1; }
export NO_PROXY=127.0.0.1 no_proxy=127.0.0.1

work="$(mktemp -d)"
pid=""
checks=0
fails=0
agent=/usr/local/lib/ibramenu-agent/ibramenu-agent
cleanup() {
    [ -x "$agent" ] && sudo "$agent" uninstall >/dev/null 2>&1
    sudo rm -rf /etc/systemd/system/ibramenu-agent.service.d
    if [ -e /etc/systemd/system/ibramenu-test.service ]; then
        sudo systemctl stop ibramenu-test.service
        sudo rm -f /etc/systemd/system/ibramenu-test.service
        sudo systemctl daemon-reload
    fi
    [ -z "$pid" ] || kill "$pid" 2>/dev/null
    rm -rf "$work"
}
trap cleanup EXIT

pass() { checks=$((checks + 1)); echo "  ok    $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -z "${2:-}" ] || echo "        $2"; }
check() { local what=$1; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi; }
refuse() { local what=$1; shift; if "$@" >/dev/null 2>&1; then fail "$what"; else pass "$what"; fi; }

web=127.0.0.1:18090
url=https://127.0.0.1:18443
# The agent of this test accepts releases signed with a key that is made here.
arch="$(go env GOARCH)"
mkdir "$work/served"
release_public="$(go run ./cmd/ibramenu-release keygen "$work/release.key")" || exit 1
build_agent() { # build_agent VERSION FILE
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$1 -X github.com/ibracorp/ibramenu/platform/internal/agent/release.PublicKeys=$release_public" \
        -o "$2" ./cmd/ibramenu-agent
}
served="$work/served/ibramenu-agent-linux-$arch"
build_agent 3.0.0 "$served" || exit 1
IBRAMENU_LISTEN="$web" IBRAMENU_AGENT_LISTEN=127.0.0.1:18443 IBRAMENU_AGENT_DIR="$work/served" IBRAMENU_DATA_DIR="$work/data" ./bin/ibramenu 2>"$work/log" &
pid=$!
for _ in $(seq 50); do curl -sf "http://$web/api/v1/health" >/dev/null && break; sleep 0.1; done
api() { curl -s -b "$work/cookies" -c "$work/cookies" -X "$1" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://$web/api/v1/$2"; }
setup_code="$(sed -n 's/.*"setup code"=//p' "$work/log")"
api POST setup "{\"code\":\"$setup_code\",\"name\":\"ada\",\"password\":\"correct horse battery\"}" | grep -q signed-in || { echo "setup failed"; cat "$work/log"; exit 1; }
pin="$(api GET hosts | jq -r .agentPort.pin)"
host() { api GET hosts | jq -c '.hosts[0] // empty'; }
wait_for() { # wait_for FILTER [SECONDS]
    for _ in $(seq $((${2:-30} * 4))); do
        [ "$(host | jq "$1" 2>/dev/null)" = true ] && return 0
        sleep 0.25
    done
    return 1
}
# The command as the web interface shows it.
install() {
    curl -fsSk --pinnedpubkey "$pin" "$url/agent/v1/install.sh" | sudo sh -s -- \
        --server "$url" --pin "$pin" --code "$1" --system read-only --services read-only --docker read-only
}
link_pid() { pgrep -xf "$agent link" | head -1; }

echo "Installing the agent with the command from the web interface"
out="$(install "$(api POST hosts/codes '{}' | jq -r .code)" 2>&1)"
if [ $? = 0 ] && grep -q "The agent is running" <<<"$out"; then pass "the install command finishes"; else fail "the install command" "$out"; fi
check "systemd runs the service, and starts it at boot" sh -c "systemctl is-active --quiet ibramenu-agent.service && systemctl is-enabled --quiet ibramenu-agent.service"
name="$(. /etc/os-release && echo "$PRETTY_NAME")"
if wait_for '.connected and .facts != null'; then
    pass "this machine appears in IBRAMENU: $(host | jq -r '.facts | "\(.os), \(.virtualization), up \(.uptimeSeconds) s"')"
else fail "this machine appears in IBRAMENU" "$(host) $(sudo journalctl -u ibramenu-agent.service --no-pager | tail -20)"; fi
check "it shows this machine's own system and name" [ "$(host | jq -r '.facts.os + "|" + .name')" = "$name|$(hostname)" ]
check "it shows what the command allowed" [ "$(host | jq -c .limits)" = '{"system":"read-only","services":"read-only","docker":"read-only"}' ]
lp="$(link_pid)"
if [ -n "$lp" ] && [ "$(awk '/^Uid:/{print $2}' "/proc/$lp/status")" != 0 ] && [ "$(awk '/^CapEff:/{print $2}' "/proc/$lp/status")" = 0000000000000000 ]; then
    pass "under systemd the network half runs without root and without capabilities"
else fail "the network half has no rights under systemd" "pid=$lp"; fi
check "only root can change the files the installer made" \
    [ "$(stat -c '%U %a' /usr/local/lib/ibramenu-agent "$agent" /etc/systemd/system/ibramenu-agent.service /etc/ibramenu-agent/policy.json | tr '\n' ' ')" = "root 755 root 755 root 644 root 644 " ]
check "an ordinary user can see what this machine allows" sh -c "$agent status | grep -q 'system read-only, services read-only, Docker read-only'"
refuse "an ordinary user cannot reach the root half" sh -c ": >/run/ibramenu-agent/helper.sock"
id="$(host | jq .id)"
check "it lists this machine's real services, with the agent's own as running" \
    [ "$(api GET "hosts/$id/services" | jq -c '.services[] | select(.unit == "ibramenu-agent.service") | [.active, .sub]')" = '["active","running"]' ]
echo "  note  $(api GET "hosts/$id/services" | jq -r '"\(.services | length) services, \([.services[] | select(.active == "failed")] | length) failed"')"
check "it reads the real log of a service" \
    sh -c "curl -s -b '$work/cookies' 'http://$web/api/v1/hosts/$id/services/ibramenu-agent.service/log?lines=50' | jq -e '.text | test(\"helper: version\")'"
out="$(install "$(api POST hosts/codes '{}' | jq -r .code)" 2>&1)"
if [ $? != 0 ] && grep -q "already has an agent" <<<"$out"; then pass "a second install is refused, with what to do"; else fail "a second install" "$out"; fi

echo "Updates and restarting a service, with the real package manager and systemd"
job_ends() { # waits until the newest change has ended, and prints it
    for _ in $(seq 480); do
        job="$(api GET "hosts/$id/jobs" | jq -c '.jobs[0]')"
        case "$(jq -r .state <<<"$job")" in queued | running) sleep 0.25 ;; *) break ;; esac
    done
    echo "$job"
}
out="$(api GET "hosts/$id/updates")"
if [ "$(jq '(.updates | type) == "array" and .listsAt > 0' <<<"$out")" = true ]; then
    pass "it reads this machine's waiting updates: $(jq -r '"\(.updates | length) waiting, \([.updates[] | select(.security)] | length) for security"' <<<"$out")"
else fail "it reads the waiting updates" "$out"; fi
out="$(api POST "hosts/$id/updates/fetch" '{}')"
if grep -q "does not allow changes to its system" <<<"$out"; then pass "while the machine only allows reading, no change is sent"; else fail "a change on a read-only machine" "$out"; fi
sudo tee /etc/systemd/system/ibramenu-test.service >/dev/null <<'UNIT'
[Unit]
Description=A throwaway service for the test of the IBRAMENU agent
[Service]
ExecStart=/bin/sleep infinity
UNIT
sudo systemctl daemon-reload
sudo systemctl start ibramenu-test.service
first="$(systemctl show -p MainPID --value ibramenu-test.service)"
echo '{"system":"manage","services":"manage","docker":"off"}' | sudo tee /etc/ibramenu-agent/policy.json >/dev/null
if wait_for '.connected and .limits.services == "manage"' 60; then pass "root allows changes in the policy file, and IBRAMENU sees it"; else fail "the new limit shows" "$(host)"; fi
api POST "hosts/$id/services/ibramenu-test.service/restart" '{}' >/dev/null
out="$(job_ends)"
second="$(systemctl show -p MainPID --value ibramenu-test.service)"
if [ "$(jq -r .state <<<"$out")" = ok ] && [ -n "$second" ] && [ "$second" != 0 ] && [ "$second" != "$first" ]; then
    pass "systemd restarts a service when IBRAMENU asks"; else fail "restarting a service" "$out first=$first second=$second"; fi
api POST "hosts/$id/updates/fetch" '{}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = ok ]; then pass "the real package manager fetches its lists when IBRAMENU asks"; else fail "fetching package lists" "$out"; fi
api POST "hosts/$id/updates/install" '{"packages":[{"name":"bash","version":"0.0.1"}]}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "no longer offered at the approved version" <<<"$out"; then
    pass "a version that the package manager does not offer is not installed"; else fail "a version that is not offered" "$out"; fi
check "while this went on, the machine stayed connected" [ "$(host | jq .connected)" = true ]


echo "The agent updates itself under systemd, and goes back if the new one cannot connect"
# A new version gets 10 seconds to reach IBRAMENU, instead of 3 minutes.
sudo mkdir -p /etc/systemd/system/ibramenu-agent.service.d
printf '[Service]\nEnvironment=IBRAMENU_AGENT_TRIAL_WAIT=10\n' | sudo tee /etc/systemd/system/ibramenu-agent.service.d/test.conf >/dev/null
sudo systemctl daemon-reload
sudo systemctl restart ibramenu-agent.service
before="$(date +%s)"
wait_for ".connected and .lastSeen >= $before" 60 || fail "the agent comes back after a restart of its service" "$(host)"
main="$(systemctl show -p MainPID --value ibramenu-agent.service)"
sign() { cp "$2" "$work/signing" && go run ./cmd/ibramenu-release sign "$work/release.key" "$1" "$arch" "$work/signing" && mv "$work/signing.sig" "$3"; }
serve() { cp "$1" "$served.next" && mv "$served.next" "$served" && cp "$2" "$served.sig"; }
printf '#!/bin/sh\n[ "$1" = version ] && echo 3.0.2 && exit 0\nsleep 600\n' >"$work/silent"
sign 3.0.2 "$work/silent" "$work/silent.sig"
serve "$work/silent" "$work/silent.sig"
api POST "hosts/$id/agent/update" '{}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = ok ]; then pass "the agent accepts a signed newer release and tries it"; else fail "trying a signed release" "$out"; fi
if wait_for '.connected and (.agentNote // "" | test("3.0.2 .* was undone: the new version did not reach IBRAMENU"))' 90; then
    pass "a new version that stays silent is undone by the watchdog"; else fail "the watchdog undoes a silent version" "$(host)"; fi
if systemctl is-active --quiet ibramenu-agent.service && [ "$(systemctl show -p MainPID --value ibramenu-agent.service)" = "$main" ] &&
    [ "$("$agent" version)" = 3.0.0 ] && [ ! -e "$agent.new" ]; then
    pass "the old agent runs again, and systemd saw no stop"; else fail "the old agent after an undone update" "$(systemctl status ibramenu-agent.service --no-pager | head -12)"; fi

build_agent 3.0.1 "$work/agent-3.0.1"
sign 3.0.1 "$work/agent-3.0.1" "$work/good.sig"
serve "$work/agent-3.0.1" "$work/good.sig"
api POST "hosts/$id/agent/update" '{}' >/dev/null
out="$(job_ends)"
for _ in $(seq 240); do [ -e "$agent.old" ] && [ ! -e "$agent.new" ] && break; sleep 0.25; done
if [ "$(jq -r .state <<<"$out")" = ok ] && wait_for '.connected and .agentVersion == "3.0.1" and (.agentNote // "") == ""' 90; then
    pass "a signed newer release that reaches IBRAMENU takes over"; else fail "updating the agent" "$out $(host)"; fi
lp="$(link_pid)"
if systemctl is-active --quiet ibramenu-agent.service && [ "$(systemctl show -p MainPID --value ibramenu-agent.service)" = "$main" ] &&
    [ "$("$agent" version)" = 3.0.1 ] && [ -n "$lp" ] && [ "$(awk '/^Uid:/{print $2}' "/proc/$lp/status")" != 0 ]; then
    pass "the new agent runs in the same service, with its network half without root"; else fail "the new agent under systemd" "$(systemctl status ibramenu-agent.service --no-pager | head -12)"; fi
check "the updated agent still answers" [ "$(api GET "hosts/$id/services" | jq '.services | length > 0')" = true ]

sudo kill -9 "$lp"
before="$(date +%s)"
if wait_for ".connected and .lastSeen > $before" 60 && [ "$(link_pid)" != "$lp" ]; then pass "the network half comes back after it is killed"; else fail "the network half comes back" "$(host)"; fi
sudo systemctl kill -s KILL ibramenu-agent.service
sleep 7
before="$(date +%s)"
if wait_for ".connected and .lastSeen >= $before" 60 && systemctl is-active --quiet ibramenu-agent.service; then
    pass "systemd starts the whole agent again after it is killed"; else fail "systemd restarts the agent" "$(host)"; fi

sudo rm -rf /etc/systemd/system/ibramenu-agent.service.d
check "uninstall finishes" sudo "$agent" uninstall
refuse "uninstall leaves no service, program, key, policy or user" sh -c "systemctl is-active --quiet ibramenu-agent.service ||
    [ -e /etc/systemd/system/ibramenu-agent.service ] || [ -e /usr/local/lib/ibramenu-agent ] || [ -e /var/lib/ibramenu-agent ] ||
    [ -e /etc/ibramenu-agent ] || id ibramenu-agent || pgrep -xf '$agent (run|link)'"

echo
if [ "$fails" = 0 ]; then
    echo "ok    all $checks checks on a real machine passed"
else
    echo "FAIL  $fails of $checks checks failed"
    sudo journalctl -u ibramenu-agent.service --no-pager | tail -30
    cat "$work/log"
    exit 1
fi
