#!/bin/bash
# Runs the real install command for the agent on THIS machine, with the real
# systemd, against an IBRAMENU started from bin/. It creates a user and a
# service as root and removes them again at the end.
#
# Only for a throwaway machine, such as GitHub's. It refuses to start unless
# IBRAMENU_THROWAWAY_MACHINE=yes is set. Needs sudo, curl and jq. With Docker
# and its Compose plugin on the machine, it also starts a throwaway Compose
# project named ibramenu-test and removes it again.
# Build first with: make build
set -u
cd "$(dirname "${BASH_SOURCE[0]}")"
[ "${IBRAMENU_THROWAWAY_MACHINE:-}" = yes ] || { echo "This changes the machine it runs on. Set IBRAMENU_THROWAWAY_MACHINE=yes on a throwaway machine."; exit 1; }
[ -d /run/systemd/system ] || { echo "this machine does not use systemd"; exit 1; }
[ -x bin/ibramenu ] || { echo "run 'make build' first"; exit 1; }
export NO_PROXY=127.0.0.1 no_proxy=127.0.0.1
# A test asks nobody outside this machine for anything.
export IBRAMENU_UPDATE_CHECK=off

work="$(mktemp -d)"
pid=""
checks=0
fails=0
agent=/usr/local/lib/ibramenu-agent/ibramenu-agent
cleanup() {
    sudo docker compose --project-name ibramenu-test down --volumes >/dev/null 2>&1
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
    curl -fsSk --pinnedpubkey "$pin" "$url/agent/v1/install.sh" | $(command -v sudo) sh -s -- \
        --server "$url" --pin "$pin" --code "$1" --system read-only --services read-only --docker read-only "${@:2}"
}
link_pid() { pgrep -xf "$agent link" | head -1; }

echo "Installing the agent with the command from the web interface"
# --with-docker is for the script alone: the agent must never be handed it. This machine has
# Docker already, so nothing is installed.
out="$(install "$(api POST hosts/codes '{}' | jq -r .code)" --with-docker 2>&1)"
if [ $? = 0 ] && grep -q "The agent is running" <<<"$out"; then pass "the install command finishes"; else fail "the install command" "$out"; fi
if grep -q "Docker is ready for apps" <<<"$out"; then pass "with --with-docker it also looks after Docker"; else fail "the install command with --with-docker" "$out"; fi
out="$(curl -fsSk --pinnedpubkey "$pin" "$url/agent/v1/install.sh" | $(command -v sudo) sh -s -- --only-docker 2>&1)"
if [ $? = 0 ] && grep -q "Docker is ready" <<<"$out"; then pass "--only-docker needs no code and leaves the agent alone"; else fail "the command with --only-docker" "$out"; fi
check "systemd runs the service, and starts it at boot" sh -c "systemctl is-active --quiet ibramenu-agent.service && systemctl is-enabled --quiet ibramenu-agent.service"
name="$(. /etc/os-release && echo "$PRETTY_NAME")"
if wait_for '.connected and .facts != null'; then
    pass "this machine appears in IBRAMENU: $(host | jq -r '.facts | "\(.os), \(.virtualization), up \(.uptimeSeconds) s"')"
else fail "this machine appears in IBRAMENU" "$(host) $(sudo journalctl -u ibramenu-agent.service --no-pager | tail -20)"; fi
check "it shows this machine's own system and name" [ "$(host | jq -r '.facts.os + "|" + .name')" = "$name|$(hostname)" ]
check "it shows what the command allowed" [ "$(host | jq -c .limits)" = '{"system":"read-only","services":"read-only","docker":"read-only"}' ]
# The address that links a Linux server to its Proxmox guest: this machine's own, read from /sys.
own=$(cat "/sys/class/net/$(ip -o route show default | awk '{print $5; exit}')/address")
check "it reports the hardware address of this machine's network interface" [ "$(host | jq --arg own "$own" '.facts.macs | index($own) != null')" = true ]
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
if grep -q "Changes to system are turned off" <<<"$out"; then pass "while the machine only allows reading, no change is sent"; else fail "a change on a read-only machine" "$out"; fi
sudo tee /etc/systemd/system/ibramenu-test.service >/dev/null <<'UNIT'
[Unit]
Description=A throwaway service for the test of the IBRAMENU agent
[Service]
ExecStart=/bin/sleep infinity
UNIT
sudo systemctl daemon-reload
sudo systemctl start ibramenu-test.service
first="$(systemctl show -p MainPID --value ibramenu-test.service)"
check "root allows changes with one command" sudo "$agent" allow system=manage services=manage docker=off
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

echo "An install that was interrupted, with the real dpkg and apt"
# What dpkg leaves behind when it is stopped halfway: a numbered file of its journal.
sudo sh -c ': >/var/lib/dpkg/updates/0001'
if [ "$(api GET "hosts/$id/updates" | jq .interrupted)" = true ]; then pass "IBRAMENU sees that an install was interrupted"; else fail "an interrupted install shows" "$(api GET "hosts/$id/updates" | head -c 300)"; fi
api POST "hosts/$id/updates/install" '{"packages":[{"name":"bash","version":"0.0.1"}]}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "Finish the interrupted install" <<<"$out"; then
    pass "nothing is installed until it is finished"; else fail "an install on top of an interrupted one" "$out"; fi
api POST "hosts/$id/updates/finish" '{}' >/dev/null
out="$(job_ends)"
if [ "$(jq -r .state <<<"$out")" = ok ] && grep -q "The interrupted install is finished" <<<"$out" && grep -q "0 upgraded" <<<"$out" &&
    [ -z "$(sudo ls /var/lib/dpkg/updates)" ] && [ "$(api GET "hosts/$id/updates" | jq '.interrupted // false')" = false ]; then
    pass "\"Finish the interrupted install\" repairs it with the real dpkg and apt, and shows what they printed"; else fail "finishing an interrupted install" "$out"; fi
# The package manager ran as a service of its own, so a restart of the agent can't stop it halfway.
if sudo journalctl --since "-10 min" --no-pager 2>/dev/null | grep -q "IBRAMENU agent: apt-get"; then
    pass "the package manager ran outside the agent's service"; else fail "the package manager ran apart" "$(sudo journalctl --since '-10 min' --no-pager | grep -i ibramenu | tail -5)"; fi
check "nothing of it is left behind" sh -c "! ls /run/ibramenu-agent-apart-* 2>/dev/null | grep -q . && ! systemctl list-units --all --no-legend 'ibramenu-agent-apart-*' | grep -q ."
check "while this went on, the machine stayed connected" [ "$(host | jq .connected)" = true ]

if ! command -v docker >/dev/null || ! sudo docker compose version >/dev/null 2>&1; then
    echo "  note  this machine has no Docker with the Compose plugin, so the Docker checks are skipped"
else
    echo "Docker, with this machine's real Docker service and a throwaway Compose project"
    out="$(api GET "hosts/$id/docker")"
    if grep -q 'allows \\"off\\" for its docker' <<<"$out"; then pass "while the machine keeps Docker to itself, IBRAMENU cannot look"; else fail "Docker that is off" "$out"; fi
    echo '{"system":"manage","services":"manage","docker":"read-only"}' | sudo tee /etc/ibramenu-agent/policy.json >/dev/null
    wait_for '.connected and .limits.docker == "read-only"' 60 || fail "the new limit for Docker shows" "$(host)"
    refuse "the agent's network half cannot open the Docker socket" sudo -u ibramenu-agent test -r /var/run/docker.sock -o -w /var/run/docker.sock
    # An older image under the name of a newer one, so that there is an update to find.
    sudo docker pull -q busybox:1.35 >/dev/null && sudo docker tag busybox:1.35 busybox:1.36
    mkdir "$work/demo"
    cat >"$work/demo/compose.yaml" <<'COMPOSE'
services:
  web:
    image: busybox:1.36
    command: ["sh", "-c", "echo web is up; sleep 3600"]
    stop_grace_period: 1s
    environment:
      DB_PASSWORD: hunter2-must-not-leave
COMPOSE
    sudo docker compose --project-name ibramenu-test --project-directory "$work/demo" up --detach >/dev/null 2>&1
    out="$(api GET "hosts/$id/docker")"
    if [ "$(jq -c '[.facts.running, (.facts.compose | length > 0), (.containers[] | select(.name == "ibramenu-test-web-1") | [.state, .project, .service])]' <<<"$out")" = '[true,true,["running","ibramenu-test","web"]]' ]; then
        pass "it shows this machine's Docker $(jq -r .facts.version <<<"$out") and the container with its Compose project"
    else fail "the Docker view" "$out"; fi
    cid="$(jq -r '.containers[] | select(.name == "ibramenu-test-web-1") | .id' <<<"$out")"
    check "it reads the container's log" sh -c "curl -s -b '$work/cookies' 'http://$web/api/v1/hosts/$id/docker/containers/$cid/log?lines=20' | jq -e '.text | test(\"web is up\")'"
    out="$(api GET "hosts/$id/docker/containers/$cid")"
    if [ "$(jq -r .name <<<"$out")" = ibramenu-test-web-1 ] && ! grep -q hunter2 <<<"$out"; then pass "the details name the container and leave its environment out"; else fail "the details of a container" "$out"; fi
    check "it lists images, networks and volumes" sh -c "[ \"\$(curl -s -b '$work/cookies' http://$web/api/v1/hosts/$id/docker/images | jq '.images | length > 0')\" = true ] &&
        [ \"\$(curl -s -b '$work/cookies' http://$web/api/v1/hosts/$id/docker/networks | jq '[.networks[].name] | index(\"ibramenu-test_default\") != null')\" = true ] &&
        [ \"\$(curl -s -b '$work/cookies' http://$web/api/v1/hosts/$id/docker/volumes | jq '.volumes | type == \"array\"')\" = true ]"
    out="$(api GET "hosts/$id/docker/image-updates")"
    digest="$(jq -r '.images[] | select(.image == "busybox:1.36" and .state == "update") | .digest' <<<"$out")"
    if [ -n "$digest" ]; then pass "the real registry has a newer busybox:1.36 than this machine, and IBRAMENU says so"; else fail "the check for image updates" "$out"; fi
    out="$(api POST "hosts/$id/docker/containers/$cid/actions" '{"action":"stop"}')"
    if grep -q "Changes to docker are turned off" <<<"$out" && [ "$(sudo docker inspect -f '{{.State.Status}}' "$cid")" = running ]; then
        pass "while the machine only allows reading Docker, no change is sent"; else fail "a Docker change on a read-only machine" "$out"; fi

    echo '{"system":"manage","services":"manage","docker":"manage"}' | sudo tee /etc/ibramenu-agent/policy.json >/dev/null
    wait_for '.connected and .limits.docker == "manage"' 60 || fail "the new limit for Docker shows" "$(host)"
    api POST "hosts/$id/docker/containers/$cid/actions" '{"action":"stop"}' >/dev/null
    out="$(job_ends)"
    if [ "$(jq -r .state <<<"$out")" = ok ] && [ "$(sudo docker inspect -f '{{.State.Status}}' "$cid")" = exited ]; then pass "Docker stops a container when IBRAMENU asks"; else fail "stopping a container" "$out"; fi
    api POST "hosts/$id/docker/projects/ibramenu-test/actions" '{"action":"start"}' >/dev/null
    out="$(job_ends)"
    if [ "$(jq -r .state <<<"$out")" = ok ] && [ "$(sudo docker inspect -f '{{.State.Status}}' "$cid")" = running ]; then pass "Docker starts a Compose project when IBRAMENU asks"; else fail "starting a project" "$out"; fi
    api POST "hosts/$id/docker/projects/ibramenu-test/update" '{"images":[{"image":"busybox:1.36","digest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}]}' >/dev/null
    out="$(job_ends)"
    if [ "$(jq -r .state <<<"$out")" = failed ] && grep -q "has changed since it was approved" <<<"$out" && [ "$(sudo docker inspect -f '{{.State.Status}}' "$cid")" = running ]; then
        pass "an image that is not the approved one is not downloaded, and the container is left alone"; else fail "an approval that does not match" "$out"; fi
    api POST "hosts/$id/docker/projects/ibramenu-test/update" "{\"images\":[{\"image\":\"busybox:1.36\",\"digest\":\"$digest\"}]}" >/dev/null
    out="$(job_ends)"
    new="$(sudo docker ps -q --no-trunc --filter name=ibramenu-test-web-1)"
    if [ "$(jq -r .state <<<"$out")" = ok ] && [ -n "$new" ] && [ "$new" != "$cid" ] &&
        [ "$(api GET "hosts/$id/docker/image-updates" | jq -r '.images[] | select(.image == "busybox:1.36") | .state')" = current ]; then
        pass "the real Compose downloads the approved image and makes the container again, and it is then up to date"
    else fail "updating a project's image" "$out"; fi
    check "while this went on, the machine stayed connected" [ "$(host | jq .connected)" = true ]
    sudo docker compose --project-name ibramenu-test down --volumes >/dev/null 2>&1

    echo "An app from the catalogue, with the real Docker and Compose"
    app_job() { # waits up to 5 minutes for the newest change, and prints it
        for _ in $(seq 300); do
            job="$(api GET "hosts/$id/jobs" | jq -c '.jobs[0]')"
            case "$(jq -r .state <<<"$job")" in queued | running) sleep 1 ;; *) break ;; esac
        done
        echo "$job"
    }
    if sudo test -e /opt/appdata/vaultwarden || sudo test -e /var/lib/ibramenu-apps/vaultwarden; then
        echo "  skip  this machine already has a Vaultwarden, so none is installed"
    else
        recipe="$(api GET catalogue | jq -r '.apps[] | select(.id == "vaultwarden") | .recipe')"
        out="$(api POST "hosts/$id/apps/dozzle/plan" '{"mode":"install","values":{}}')"
        if [ "$(jq '.ok == false and ([.checks[] | select(.state == "stop")] | length > 0)' <<<"$out")" = true ]; then
            pass "an app that wants the Docker socket is stopped at the check, because this machine does not allow that"; else fail "special access that is not allowed" "$out"; fi
        out="$(api POST "hosts/$id/apps/vaultwarden/apply" '{"mode":"install","recipe":"0000000000000000000000000000000000000000000000000000000000000000","values":{}}')"
        if grep -q "recipe has changed" <<<"$out" && ! sudo test -e /opt/appdata/vaultwarden; then pass "a request for another recipe than the one shown is refused"; else fail "another recipe" "$out"; fi
        api POST "hosts/$id/apps/vaultwarden/apply" "{\"mode\":\"install\",\"recipe\":\"$recipe\",\"values\":{}}" >/dev/null
        out="$(app_job)"
        app="$(api GET "hosts/$id/apps" | jq -c '.apps[] | select(.id == "vaultwarden")')"
        if [ "$(jq -r .state <<<"$out")" = ok ] && [ "$(jq -r '.state + "|" + (.running > 0 | tostring)' <<<"$app")" = "installed|true" ] &&
            curl -s -o /dev/null --fail "http://127.0.0.1:$(jq -r .webPort <<<"$app")/alive"; then
            pass "it installs Vaultwarden, and the app answers"
        else fail "installing an app" "$out $app"; fi
        check "Compose was given the files that only root can open" sh -c "[ \"\$(sudo stat -c %a /var/lib/ibramenu-apps/vaultwarden)\" = 700 ] &&
            sudo docker inspect -f '{{index .Config.Labels \"com.docker.compose.project.config_files\"}}' vaultwarden | grep -q '^/var/lib/ibramenu-apps/vaultwarden/compose.yaml\$'"
        api POST "hosts/$id/apps/vaultwarden/remove" '{"deleteData":false}' >/dev/null
        out="$(app_job)"
        if [ "$(jq -r .state <<<"$out")" = ok ] && [ -z "$(sudo docker ps -aq --filter name=^vaultwarden\$)" ] && sudo test -d /opt/appdata/vaultwarden/data; then
            pass "removing it keeps its data"; else fail "removing an app" "$out"; fi
        out="$(api POST "hosts/$id/apps/vaultwarden/remove" '{"deleteData":true,"password":"wrong"}')"
        if sudo test -d /opt/appdata/vaultwarden/data && [ "$(api GET "hosts/$id/jobs" | jq -r '.jobs[0].action')" = app-remove ]; then
            pass "deleting its data is refused without the right password"; else fail "deleting data with a wrong password" "$out"; fi
        api POST "hosts/$id/apps/vaultwarden/remove" '{"deleteData":true,"password":"correct horse battery"}' >/dev/null
        out="$(app_job)"
        if [ "$(jq -r .state <<<"$out")" = ok ] && ! sudo test -e /opt/appdata/vaultwarden && ! sudo test -e /var/lib/ibramenu-apps/vaultwarden; then
            pass "with the password, its data and its files are deleted"; else fail "deleting an app's data" "$out"; fi
    fi
fi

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
if wait_for '.connected and (.agentNote // "" | test("3.0.2 .* was rolled back: the new version couldn.t reach IBRAMENU"))' 90; then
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

echo "Replacing the agent by hand, with the command from the guide"
# What a server with an agent from a build of the code needs once. It is not signed.
build_agent 3.0.5-dev "$work/agent-by-hand"
cp "$work/agent-by-hand" "$served.next" && mv "$served.next" "$served" && rm -f "$served.sig"
sed -n '/<!-- replace-agent -->/,/<!-- \/replace-agent -->/p' docs/linux-servers.md | grep -v '^<!--\|^```' >"$work/replace.sh"
limits="$(host | jq -c .limits)"
out="$(sudo sh "$work/replace.sh" 2>&1)"
if [ $? = 0 ] && grep -qx 3.0.5-dev <<<"$out"; then pass "the command finishes and prints the new version"; else fail "the command from the guide" "$out"; fi
if wait_for ".connected and .agentVersion == \"3.0.5-dev\" and .id == $id" 60 && [ "$(api GET hosts | jq '.hosts | length')" = 1 ] &&
    [ "$(host | jq -c .limits)" = "$limits" ]; then
    pass "the same server is connected again with the new agent and its settings"; else fail "the server after its agent was replaced by hand" "$(host)"; fi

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
