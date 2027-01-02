#!/bin/bash
# Rehearses the update from the release before to a new one, the way people
# do it, and the way back:
#
#   release/rehearse-upgrade.sh                       builds both images here, with a throwaway key
#   release/rehearse-upgrade.sh OLD_IMAGE NEW_IMAGE   uses two images that exist
#
# It starts the older image the way compose.yaml runs it, sets it up, and
# adds a Debian container as a Linux server with the agent that the older
# image hands out. Then it swaps in the new image on the same data, as
# "docker compose pull && docker compose up -d" does, and checks:
#
#   - the new version opens the data of the older one,
#   - whoever was signed in stays signed in, and the password still works,
#   - the server is still in the list and its agent connects again,
#   - "Update all agents" brings the agent to the new version, which only
#     works when the new image holds agents signed with the key that the
#     older agent trusts,
#   - "Go back to the version before" from docs/update.md works as written.
#
# Without arguments, the older image is built from the code of the newest
# v3 tag and the new one from the code as it is here, both with a key that
# is made here and thrown away, because the agents of a published release
# only take programs signed with the project's own key. That runs with every
# pull request. Before a release is drafted, GitHub runs it with the
# published image of the release before and the image that is about to be
# published, with its real signatures.
#
# Needs Docker, jq and curl, and for building also Go and git with the tags.
# Touches nothing outside its own containers, volume and network.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

run="ibramenu-upgrade-$$"
work="$(mktemp -d)"
server="$run-server"
linux="$run-linux"
checks=0
fails=0
built=()

cleanup() {
    docker rm -f "$server" "$linux" "$run-copy" >/dev/null 2>&1
    docker volume rm "$run" >/dev/null 2>&1
    docker network rm "$run" >/dev/null 2>&1
    [ ${#built[@]} -eq 0 ] || docker image rm -f "${built[@]}" >/dev/null 2>&1
    [ ! -d "$work/old-code" ] || git worktree remove --force "$work/old-code" >/dev/null 2>&1
    rm -rf "$work"
}
trap cleanup EXIT

pass() { checks=$((checks + 1)); echo "  ok    $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -z "${2:-}" ] || echo "        $2"; }
stop() { echo "STOP  $1"; [ -z "${2:-}" ] || echo "$2"; exit 1; }
section() { echo; echo "$1"; }

# build_image TAG CODE VERSION: an image from a copy of CODE (a platform
# folder), with the throwaway key in place of the project's and its agents
# signed with it.
build_image() {
    local tag=$1 code=$2 version=$3 copy="$work/build-$3"
    mkdir -p "$copy/platform"
    cp "$(dirname "$code")/LICENSE" "$copy/" 2>/dev/null || true
    tar -C "$code" -c --exclude=./bin --exclude=./data --exclude=./web/node_modules --exclude='./web/dist/assets' . | tar -x -C "$copy/platform"
    (
        set -e
        cd "$copy/platform"
        echo "$public" >release/public-key
        rm -rf "release/signatures/$version"
        release/build-agents.sh "$version" "$copy/agents"
        mkdir -p "release/signatures/$version"
        for arch in amd64 arm64; do
            (cd "$here" && go run ./cmd/ibramenu-release sign "$work/key" "$version" "$arch" "$copy/agents/ibramenu-agent-linux-$arch")
            mv "$copy/agents/ibramenu-agent-linux-$arch.sig" "release/signatures/$version/"
        done
        docker build --progress plain --build-arg VERSION="$version" --build-arg RELEASE=yes -t "$tag" . >"$copy/log" 2>&1
    ) || { tail -40 "$copy/log" 2>/dev/null; stop "couldn't build the image of $version"; }
    built+=("$tag")
}

here="$PWD"
if [ $# -eq 2 ]; then
    old_image=$1
    new_image=$2
elif [ $# -eq 0 ]; then
    section "Building the release before and this code, with a throwaway key"
    tag="$(git describe --tags --abbrev=0 --match 'v3.*' HEAD 2>/dev/null)" ||
        stop "couldn't find the newest v3 tag. This needs the whole history with its tags: git fetch --tags"
    public="$(go run ./cmd/ibramenu-release keygen "$work/key")" || stop "couldn't make a throwaway key"
    git worktree add -q --detach "$work/old-code" "$tag" || stop "couldn't read the code of $tag"
    old_image="$run:old"
    new_image="$run:new"
    build_image "$old_image" "$work/old-code/$(git rev-parse --show-prefix)" "${tag#v}"
    echo "  built $old_image from the code of $tag"
    # Newer than any version that will ever be released.
    build_image "$new_image" "$here" 3.999.0
    echo "  built $new_image from the code here"
else
    stop "use: release/rehearse-upgrade.sh [OLD_IMAGE NEW_IMAGE]"
fi
old="$(docker run --rm "$old_image" version)" || stop "couldn't run $old_image"
new="$(docker run --rm "$new_image" version)" || stop "couldn't run $new_image"
echo
echo "From $old ($old_image) to $new ($new_image)"

api() { # api METHOD PATH [JSON]
    curl -sk --noproxy 127.0.0.1 -b "$work/cookies" -c "$work/cookies" -X "$1" -H 'Content-Type: application/json' \
        ${3:+-d "$3"} "https://127.0.0.1:$web_port/api/v1/$2"
}
host() { api GET hosts | jq -c '.hosts[0]'; }
# wait_for FILTER [SECONDS]: until jq's FILTER is true for the server.
wait_for() {
    for _ in $(seq $((${2:-30} * 2))); do
        [ "$(host | jq "$1" 2>/dev/null)" = true ] && return 0
        sleep 0.5
    done
    return 1
}
# start_server IMAGE: the way compose.yaml runs it, on the same volume and
# under the same name, so that agents find it again.
start_server() {
    docker rm -f "$server" >/dev/null 2>&1
    docker run -d --name "$server" --network "$run" -p 127.0.0.1::8090 -v "$run:/data" \
        --user 65532:65532 --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges:true \
        --memory 512m "$1" >/dev/null || return 1
    web_port="$(docker port "$server" 8090 | head -1 | sed 's/.*://')"
    for _ in $(seq 120); do
        curl -skf --noproxy 127.0.0.1 "https://127.0.0.1:$web_port/api/v1/health" >/dev/null && return 0
        [ "$(docker inspect -f '{{.State.Running}}' "$server" 2>/dev/null)" = true ] || return 1
        sleep 0.5
    done
    return 1
}
agent=/usr/local/lib/ibramenu-agent/ibramenu-agent
arch="$(docker version -f '{{.Server.Arch}}')"

section "1. The release before, $old, set up with one Linux server"
docker network create "$run" >/dev/null || stop "couldn't make a network"
docker volume create "$run" >/dev/null || stop "couldn't make a volume"
start_server "$old_image" || stop "$old does not start" "$(docker logs "$server" 2>&1 | tail -20)"
setup_code="$(docker logs "$server" 2>&1 | sed -n 's/.*"setup code"=//p' | head -1)"
api POST setup "{\"code\":\"$setup_code\",\"name\":\"ada\",\"password\":\"correct horse battery\"}" | grep -q signed-in ||
    stop "couldn't set up $old" "$(docker logs "$server" 2>&1 | tail -20)"
pass "$old starts on an empty volume and is set up"

# A Debian container stands in for a Linux server. It gets the agent that
# the older image hands out, as the command on the Linux servers page does.
docker create --name "$run-copy" "$old_image" >/dev/null && docker cp "$run-copy:/agents/ibramenu-agent-linux-$arch" "$work/agent-old" >/dev/null ||
    stop "couldn't take the agent out of $old_image"
docker rm -f "$run-copy" >/dev/null
docker run -d --name "$linux" --hostname upgrade-linux --network "$run" debian:bookworm-slim sleep infinity >/dev/null ||
    stop "couldn't start a Debian container"
docker cp "$work/agent-old" "$linux:/agent-old" >/dev/null
docker exec "$linux" sh -c "umask 022 && mkdir -p /usr/local/lib/ibramenu-agent && cp /agent-old $agent && chmod 755 $agent &&
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin ibramenu-agent" ||
    stop "couldn't put the agent on the Debian container"
pin="$(api GET hosts | jq -r .agentPort.pin)"
code="$(api POST hosts/codes '{}' | jq -r .code)"
out="$(docker exec "$linux" $agent enrol --server "https://$server:8443" --pin "$pin" --code "$code" --system manage 2>&1)" ||
    stop "couldn't add the Debian container as a server" "$out"
# A new version of the agent gets 15 seconds to reach IBRAMENU, instead of 3 minutes.
docker exec -d -e IBRAMENU_AGENT_TRIAL_WAIT=15 "$linux" sh -c "exec $agent run >>/var/log/agent.log 2>&1"
if wait_for ".connected and .agentVersion == \"$old\""; then pass "a Linux server is added and connected, with the agent of $old"
else stop "the server does not connect to $old" "$(host) $(docker exec "$linux" tail -5 /var/log/agent.log 2>&1)"; fi
host_id="$(host | jq .id)"

section "2. Update to $new on the same data"
docker rm -f "$server" >/dev/null
if start_server "$new_image"; then pass "$new starts on the data of $old"
else fail "$new starts on the data of $old" "$(docker logs "$server" 2>&1 | tail -20)"; echo; echo "FAILED"; exit 1; fi
[ "$(docker exec "$server" /ibramenu version)" = "$new" ] && pass "the program that runs says $new" || fail "the program that runs says $new"
if api GET session | grep -q signed-in; then pass "whoever was signed in is still signed in"; else fail "whoever was signed in is still signed in" "$(api GET session)"; fi
rm -f "$work/cookies"
if api POST session '{"name":"ada","password":"correct horse battery"}' | grep -q signed-in; then pass "the password still works"
else fail "the password still works"; fi
[ "$(host | jq .id)" = "$host_id" ] && pass "the server is still in the list" || fail "the server is still in the list" "$(api GET hosts)"
if wait_for ".connected and .agentVersion == \"$old\"" 120; then pass "its agent, still $old, connects to $new"
else fail "the agent of $old connects to $new" "$(host) $(docker exec "$linux" tail -5 /var/log/agent.log 2>&1)"; fi
# The copy is only made when the update changed the database.
copy=no
docker exec "$server" /ibramenu version >/dev/null 2>&1 && docker cp "$server:/data/before-update/ibramenu.db" "$work/before.db" >/dev/null 2>&1 && copy=yes
if [ "$copy" = yes ]; then pass "a copy of the database as $old left it is in before-update"
else echo "  note  no copy in before-update: this update did not change the database"; fi

section "3. Update all agents"
if [ "$(api GET hosts | jq -r ".agentPort.releases.$arch")" = "$new" ]; then pass "$new hands out a signed agent"
else fail "$new hands out a signed agent" "$(api GET hosts | jq -c .agentPort)"; fi
api POST hosts/agent-updates '{}' >"$work/run"
state=""
for _ in $(seq 360); do
    state="$(api GET hosts | jq -r '.agentRun.state // ""')"
    case "$state" in ok | failed | stopped) break ;; esac
    sleep 0.5
done
if [ "$state" = ok ]; then pass "the run ends well"
else fail "the run ends well" "$(cat "$work/run") $(api GET hosts | jq -c .agentRun) $(docker exec "$linux" tail -8 /var/log/agent.log 2>&1)"; fi
if wait_for ".connected and .agentVersion == \"$new\" and (.agentNote // \"\") == \"\"" 60 && [ "$(docker exec "$linux" $agent version)" = "$new" ]; then
    pass "the server's agent is now $new, and stays connected"
else fail "the server's agent is now $new" "$(host) $(docker exec "$linux" tail -8 /var/log/agent.log 2>&1)"; fi

section "4. Go back to the version before, as docs/update.md says"
docker rm -f "$server" >/dev/null
if [ "$copy" = yes ]; then
    # The commands of the guide, with this rehearsal's volume.
    if ! docker run --rm -v "$run:/data" alpine sh -c \
        'cd /data && cp before-update/ibramenu.db ibramenu.db && rm -f ibramenu.db-wal ibramenu.db-shm && chown 65532:65532 ibramenu.db' >"$work/log" 2>&1; then
        fail "the copy can be put back" "$(cat "$work/log")"
    fi
fi
if start_server "$old_image"; then pass "$old starts again"
else fail "$old starts again" "$(docker logs "$server" 2>&1 | tail -20)"; fi
[ "$(docker exec "$server" /ibramenu version 2>/dev/null)" = "$old" ] && pass "the program that runs says $old" || fail "the program that runs says $old"
rm -f "$work/cookies"
if api POST session '{"name":"ada","password":"correct horse battery"}' | grep -q signed-in; then pass "the password works there"
else fail "the password works there"; fi
[ "$(host | jq .id)" = "$host_id" ] && pass "the server is in its list" || fail "the server is in its list" "$(api GET hosts)"
if wait_for ".connected and .agentVersion == \"$new\"" 120; then pass "the newer agent connects to $old"
else fail "the newer agent connects to $old" "$(host) $(docker exec "$linux" tail -5 /var/log/agent.log 2>&1)"; fi

echo
if [ "$fails" -gt 0 ]; then echo "FAILED: $fails of $checks checks"; exit 1; fi
echo "ok    the update from $old to $new and the way back: $checks checks"
