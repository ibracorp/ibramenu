#!/bin/bash
# Builds the container image and checks it the way compose.yaml runs it:
# without root, without rights, with a read-only system and 512 MB of memory.
# Give the name of an image as the argument to check that one without building.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

image="${1:-}"
name="ibramenu-test-$$"
port=18092
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; docker volume rm "$name" >/dev/null 2>&1 || true' EXIT
fail() { echo "FAIL  $1"; docker logs "$name" 2>&1 | tail -20 || true; exit 1; }

if [ -z "$image" ]; then
    image="ibramenu:test"
    docker build -q -t "$image" . >/dev/null
fi
docker run -d --name "$name" -p "127.0.0.1:$port:8090" -v "$name:/data" \
    --user 65532:65532 --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges:true \
    --memory 512m --cpus 1 "$image" >/dev/null

# Docker's own health check uses the program's "healthcheck" command.
for _ in $(seq 60); do
    state="$(docker inspect -f '{{.State.Health.Status}}' "$name")"
    [ "$state" = healthy ] && break
    [ "$(docker inspect -f '{{.State.Running}}' "$name")" = true ] || fail "the container stopped"
    sleep 1
done
[ "$state" = healthy ] || fail "the container does not become healthy"

# The certificate is one that IBRAMENU made on its first start, so curl cannot know it.
grep -q '/assets/' <<<"$(curl -sfk --noproxy 127.0.0.1 "https://127.0.0.1:$port/")" || fail "the web interface is not in the image, or not served with HTTPS"
grep -q 'Continue with HTTPS' <<<"$(curl -sf --noproxy 127.0.0.1 "http://127.0.0.1:$port/")" || fail "plain HTTP does not lead to HTTPS"
grep -q 'made by IBRAMENU' <<<"$(docker exec "$name" /ibramenu certificate 2>&1)" || fail "the certificate command does not run in the container"
grep -q '"setup code"=' <<<"$(docker logs "$name" 2>&1)" || fail "the log has no setup code"
[ "$(docker inspect -f '{{.Config.User}}' "$image")" = "65532:65532" ] || fail "the image runs as root"
[ "$(docker inspect -f '{{index .Config.Labels "com.centurylinklabs.watchtower.enable"}}' "$image")" = false ] ||
    fail "the image does not tell Watchtower to leave it alone"
grep -q "no administrator yet" <<<"$(docker exec "$name" /ibramenu reset-password 2>&1 || true)" || fail "reset-password does not run in the container"
! docker exec "$name" /bin/sh -c true >/dev/null 2>&1 || fail "the image has a shell"
# The agents that Linux servers download are in the image, for both kinds of processor.
[ "$(docker run --rm --entrypoint "/agents/ibramenu-agent-linux-$(docker version -f '{{.Server.Arch}}')" "$image" version)" != "" ] ||
    fail "the image has no agent for this kind of processor"
grep -q '"the agent port is open"\|the agent port is open' <<<"$(docker logs "$name" 2>&1)" || fail "the agent port is not open in the container"

# The demo runs the same way, and needs no volume.
docker rm -f "$name" >/dev/null
docker run -d --name "$name" -p "127.0.0.1:$port:8090" --user 65532:65532 --read-only --tmpfs /tmp --cap-drop ALL \
    --security-opt no-new-privileges:true "$image" demo >/dev/null
for _ in $(seq 60); do
    grep -q '"demo":{' <<<"$(curl -sk --noproxy 127.0.0.1 "https://127.0.0.1:$port/api/v1/session")" && break
    [ "$(docker inspect -f '{{.State.Running}}' "$name")" = true ] || fail "the demo stopped"
    sleep 1
done
grep -q '"demo":{' <<<"$(curl -sk --noproxy 127.0.0.1 "https://127.0.0.1:$port/api/v1/session")" || fail "the demo does not start in the container"
docker rm -f "$name" >/dev/null
docker run --rm -d --name "$name" -p "127.0.0.1:$port:8090" "$image" demo >/dev/null
for _ in $(seq 60); do
    grep -q '"demo":{' <<<"$(curl -sk --noproxy 127.0.0.1 "https://127.0.0.1:$port/api/v1/session")" && break
    sleep 1
done
grep -q '"demo":{' <<<"$(curl -sk --noproxy 127.0.0.1 "https://127.0.0.1:$port/api/v1/session")" || fail "the demo does not start with a plain docker run"

# The public demo gives a visitor a demo of their own, with the limits of its Compose file.
docker rm -f "$name" >/dev/null 2>&1 || true
docker run -d --name "$name" -p "127.0.0.1:$port:8090" --user 65532:65532 --read-only \
    --tmpfs /tmp:size=384m,mode=1777,noexec,nosuid,nodev --cap-drop ALL --security-opt no-new-privileges:true \
    --memory 1536m --pids-limit 600 "$image" public-demo >/dev/null
for _ in $(seq 30); do
    curl -s --noproxy 127.0.0.1 "http://127.0.0.1:$port/" | grep -q "Start the demo" && break
    sleep 1
done
curl -s --noproxy 127.0.0.1 "http://127.0.0.1:$port/" | grep -q "Start the demo" || fail "the public demo does not show its start page"
jar=$(mktemp)
[ "$(curl -s --noproxy 127.0.0.1 -c "$jar" -o /dev/null -w '%{http_code}' -X POST "http://127.0.0.1:$port/demo/start")" = 303 ] ||
    fail "the public demo does not start a demo for a visitor"
grep -q '"ends":' <<<"$(curl -s --noproxy 127.0.0.1 -b "$jar" "http://127.0.0.1:$port/api/v1/session")" ||
    fail "a visitor does not reach their own demo"
rm -f "$jar"

# The data must survive a new container.
docker rm -f "$name" >/dev/null
docker run -d --name "$name" -v "$name:/data" --user 65532:65532 --read-only --tmpfs /tmp --cap-drop ALL "$image" >/dev/null
sleep 2
[ "$(docker inspect -f '{{.State.Running}}' "$name")" = true ] || fail "a second container cannot use the data"

echo "ok    the image works ($(docker image inspect -f '{{.Size}}' "$image" | awk '{printf "%.0f MB", $1/1000000}'))"
