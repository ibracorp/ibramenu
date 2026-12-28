#!/bin/bash
# Checks that an image is a release:  release/check-image.sh IMAGE VERSION
# It must say that version, and hold the agents with exactly the signatures
# that are in release/signatures. Needs Docker and Go.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

image="${1:?use: release/check-image.sh IMAGE VERSION}"
version="${2:?use: release/check-image.sh IMAGE VERSION}"
work="$(mktemp -d)"
name="ibramenu-check-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
fail() { echo "FAIL  $1"; exit 1; }

[ "$(docker run --rm "$image" version)" = "$version" ] || fail "the image does not say that it is version $version"
docker create --name "$name" "$image" >/dev/null
docker cp "$name:/agents" "$work/agents" >/dev/null
for arch in amd64 arm64; do
    cmp -s "$work/agents/ibramenu-agent-linux-$arch.sig" "release/signatures/$version/ibramenu-agent-linux-$arch.sig" ||
        fail "the image does not hold the signature of the $arch agent"
done
# The same check that an agent makes before it takes an update, on what the image really holds.
rm "$work"/agents/*.sig
go run ./cmd/ibramenu-release attach release/public-key release/signatures "$version" "$work/agents" >/dev/null ||
    fail "the agents in the image are not the ones that were signed"
native="$work/agents/ibramenu-agent-linux-$(go env GOARCH)"
chmod +x "$native"
[ "$("$native" version)" = "$version" ] || fail "the agent in the image does not say that it is version $version"
echo "ok    $image is $version, with signed agents for amd64 and arm64"
