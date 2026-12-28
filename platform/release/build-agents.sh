#!/bin/sh
# Builds the agent that Linux servers download from IBRAMENU, for each kind
# of processor:  release/build-agents.sh VERSION FOLDER [PUBLIC KEYS]
#
# This is the only place that says how an agent is built. The Makefile, the
# container image and release/sign.sh all use it, because a release only
# works when the image holds exactly the programs that were signed: the same
# code, the same version of Go and the same settings give the same file,
# byte for byte, on any computer.
#
# PUBLIC KEYS are the public halves of the release keys that the agents
# accept updates from, separated by commas. Without the argument they come
# from release/public-key. Without any key the agents work, and never update
# themselves.
set -eu
cd "$(dirname "$0")/.."

version="${1:?use: release/build-agents.sh VERSION FOLDER [PUBLIC KEYS]}"
out="${2:?use: release/build-agents.sh VERSION FOLDER [PUBLIC KEYS]}"
if [ $# -ge 3 ]; then
    public="$3"
elif [ -f release/public-key ]; then
    public="$(grep -v '^[[:space:]]*#' release/public-key | tr -d ' \t\r' | grep . | paste -sd, -)"
else
    public=""
fi

case "$public" in *PRIVATE*)
    echo "release/public-key holds a PRIVATE key. Take it out at once, and if it was ever pushed or sent anywhere, make a new key." >&2
    exit 1 ;;
esac

# The version of Go that go.mod names, and nothing that this computer sets.
GOTOOLCHAIN="go$(awk '$1 == "go" { print $2; exit }' go.mod)"
export GOTOOLCHAIN CGO_ENABLED=0 GOOS=linux GOFLAGS= GOEXPERIMENT= GOAMD64=v1 GOARM64=v8.0
unset GOFIPS140 GOARM

mkdir -p "$out"
for arch in amd64 arm64; do
    GOARCH=$arch go build -trimpath -buildvcs=false \
        -ldflags "-s -w -buildid= -X main.version=$version -X github.com/ibracorp/ibramenu/platform/internal/agent/release.PublicKeys=$public" \
        -o "$out/ibramenu-agent-linux-$arch" ./cmd/ibramenu-agent
done
