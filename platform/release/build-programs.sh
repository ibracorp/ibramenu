#!/bin/sh
# Builds the packages for installing IBRAMENU without Docker, for each kind
# of processor:  release/build-programs.sh VERSION FOLDER
#
# Out come FOLDER/ibramenu-VERSION-linux-amd64.tar.gz, the same for arm64,
# the three files that people download first (install.sh, proxmox-install.sh
# and compose.yaml), and FOLDER/SHA256SUMS, which lists all five. They are
# attached to the release, so that what the guide tells people to download
# and run belongs to a version, and does not change when the code does.
# A package holds the server program with the web
# interface inside, the agents that Linux servers download from it, the
# service file, packaging/install.sh, which puts them in place, and the licences.
#
# The agents are built by release/build-agents.sh, like everywhere else. For
# a version that the project signed (release/signatures/VERSION), or with
# RELEASE=yes, the signatures are checked and put beside the agents, and the
# build stops when they don't fit. Needs Go, Node.js and npm.
set -eu
cd "$(dirname "$0")/.."

version="${1:?use: release/build-programs.sh VERSION FOLDER}"
out="${2:?use: release/build-programs.sh VERSION FOLDER}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The web interface is inside the server program.
[ -d web/node_modules ] || (cd web && npm ci)
(cd web && npm run build)
touch web/dist/.gitkeep

release/build-agents.sh "$version" "$work/agents"
if [ "${RELEASE:-}" = yes ] || [ -d "release/signatures/$version" ]; then
    go run ./cmd/ibramenu-release attach release/public-key release/signatures "$version" "$work/agents"
fi

for arch in amd64 arm64; do
    name="ibramenu-$version-linux-$arch"
    mkdir -p "$work/$name/agents"
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -buildvcs=false \
        -ldflags "-s -w -X main.version=$version" -o "$work/$name/ibramenu" ./cmd/ibramenu
    cp "$work"/agents/* "$work/$name/agents/"
    cp packaging/ibramenu.service packaging/install.sh ../LICENSE "$work/$name/"
    # The licences of what IBRAMENU is built with. They are inside the program too.
    cp web/public/third-party-licenses.txt "$work/$name/THIRD-PARTY-LICENSES.txt"
    echo "$version" >"$work/$name/VERSION"
    chmod 755 "$work/$name/ibramenu" "$work/$name"/agents/ibramenu-agent-linux-* "$work/$name/install.sh"
    chmod 644 "$work/$name"/agents/*.sig 2>/dev/null || true
    tar -C "$work" --sort=name --owner=0 --group=0 --numeric-owner -czf "$out/$name.tar.gz" "$name"
done
# What people download before they have a package: the two installers and the
# Compose file for the image.
cp packaging/install.sh packaging/proxmox-install.sh release/compose.yaml "$out/"
chmod 644 "$out/install.sh" "$out/proxmox-install.sh" "$out/compose.yaml"
(cd "$out" && sha256sum "ibramenu-$version-linux-amd64.tar.gz" "ibramenu-$version-linux-arm64.tar.gz" \
    install.sh proxmox-install.sh compose.yaml >SHA256SUMS)
echo "Built in $out:"
ls -l "$out"
