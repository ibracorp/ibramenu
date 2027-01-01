#!/bin/bash
# Goes through a whole release with a key that is made here and thrown away,
# and publishes nothing:  release/rehearse.sh
#
# It signs the agents outside Docker the way release/sign.sh does, builds
# the image the way the release workflow does, and checks that the image
# only comes out when the signatures fit. That proves on every change that
# the agents built in the image are, byte for byte, the ones built on the
# computer that signs. Needs Docker and Go.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

version="3.0.0-preview.999"
work="$(mktemp -d)"
trap 'rm -rf "$work"; docker image rm -f ibramenu:rehearsal >/dev/null 2>&1 || true' EXIT
fail() { echo "FAIL  $1"; exit 1; }

# A copy, so that the made-up key and signatures never land in the real folder.
mkdir "$work/platform"
# The licence, which is in the folder above, goes into the packages.
cp ../LICENSE "$work/"
tar -c --exclude=./bin --exclude=./data --exclude=./web/node_modules --exclude='./web/dist/assets' . | tar -x -C "$work/platform"
cd "$work/platform"
rm -rf release/public-key "release/signatures/$version"

if docker build --progress plain --build-arg VERSION="$version" --build-arg RELEASE=yes -t ibramenu:rehearsal . >"$work/log" 2>&1; then
    fail "a release was built without a release key"
fi
grep -q "no release key yet" "$work/log" || { cat "$work/log"; fail "the build without a release key stopped for another reason"; }
echo "ok    without the release key, no release is built"

go run ./cmd/ibramenu-release keygen "$work/key" >release/public-key
if docker build --progress plain --build-arg VERSION="$version" --build-arg RELEASE=yes -t ibramenu:rehearsal . >"$work/log" 2>&1; then
    fail "a release was built without signatures"
fi
grep -q "is not signed for" "$work/log" || { cat "$work/log"; fail "the build without signatures stopped for another reason"; }
echo "ok    without signatures, no release is built"

release/build-agents.sh "$version" "$work/agents"
mkdir -p "release/signatures/$version"
for arch in amd64 arm64; do
    go run ./cmd/ibramenu-release sign "$work/key" "$version" "$arch" "$work/agents/ibramenu-agent-linux-$arch"
    mv "$work/agents/ibramenu-agent-linux-$arch.sig" "release/signatures/$version/"
done
docker build --progress plain --build-arg VERSION="$version" --build-arg RELEASE=yes -t ibramenu:rehearsal . >"$work/log" 2>&1 ||
    { cat "$work/log"; fail "the image does not build the agents that were signed outside it"; }
echo "ok    the image builds exactly the agents that were signed outside it"
release/check-image.sh ibramenu:rehearsal "$version"
./test-image.sh ibramenu:rehearsal

# The packages for installing without Docker hold the same signed agents.
RELEASE=yes release/build-programs.sh "$version" "$work/programs" >"$work/log" 2>&1 ||
    { cat "$work/log"; fail "the packages do not build with the agents that were signed"; }
for arch in amd64 arm64; do
    tar -tzf "$work/programs/ibramenu-$version-linux-$arch.tar.gz" | grep -c "/agents/ibramenu-agent-linux-a[rm][md]64\.sig\$" | grep -qx 2 ||
        fail "the package for $arch does not hold the signatures of both agents"
    tar -tzf "$work/programs/ibramenu-$version-linux-$arch.tar.gz" | grep -c "/LICENSE\$\|/THIRD-PARTY-LICENSES\.txt\$" | grep -qx 2 ||
        fail "the package for $arch does not hold the licences"
done
(cd "$work/programs" && sha256sum -c SHA256SUMS >/dev/null) || fail "the checksums do not fit the packages"
echo "ok    the packages for installing without Docker hold the signed agents"

# The files that people download first go on the release as they are in the
# code, and the list of checksums names each of them once.
for file in packaging/install.sh packaging/proxmox-install.sh release/compose.yaml; do
    name="$(basename "$file")"
    cmp -s "$file" "$work/programs/$name" || fail "$name beside the packages is not the one in the code"
    [ "$(grep -c " $name\$" "$work/programs/SHA256SUMS")" = 1 ] || fail "the checksums do not name $name once"
done
[ "$(wc -l <"$work/programs/SHA256SUMS")" = 5 ] || fail "the list of checksums does not have five lines"
echo "ok    the installers and the Compose file go on the release, with their checksums"

# After a release, the guide's download commands are pointed at it. That is
# refused while the release has no files, and leaves no command on a branch.
mkdir -p "$work/served/v$version"
if IBRAMENU_DOWNLOADS="file://$work/served" release/name-in-guide.sh "$version" >"$work/log" 2>&1; then
    fail "the guide was pointed at a release that has no files yet"
fi
cp "$work/programs/SHA256SUMS" "$work/served/v$version/"
IBRAMENU_DOWNLOADS="file://$work/served" release/name-in-guide.sh "$version" >"$work/log" 2>&1 ||
    { cat "$work/log"; fail "the guide could not be pointed at the release"; }
for name in install.sh proxmox-install.sh compose.yaml; do
    grep -q "https://github.com/ibracorp/ibramenu/releases/download/v$version/$name" docs/install.md ||
        fail "the install page does not download $name from the release"
done
if grep -rn "raw.githubusercontent.com/ibracorp/ibramenu/v3" ./*.md docs/*.md | grep -v "/v$version/"; then
    fail "a download command of the guide names something else than the release"
fi
echo "ok    the guide's download commands can be pointed at a release, and only at one that has its files"

# A signature for a program that then changed must stop the build.
sed -i 's/use: ibramenu-agent enrol/use: ibramenu-agent changed enrol/' cmd/ibramenu-agent/main.go
grep -q "ibramenu-agent changed enrol" cmd/ibramenu-agent/main.go || fail "this rehearsal no longer changes the agent's code"
if docker build --progress plain --build-arg VERSION="$version" --build-arg RELEASE=yes -t ibramenu:rehearsal . >"$work/log" 2>&1; then
    fail "a release was built from code that changed after it was signed"
fi
grep -q "not the one that was signed" "$work/log" || { cat "$work/log"; fail "the build of changed code stopped for another reason"; }
if RELEASE=yes release/build-programs.sh "$version" "$work/changed" >"$work/log" 2>&1; then
    fail "packages were built from code that changed after it was signed"
fi
grep -q "not the one that was signed" "$work/log" || { cat "$work/log"; fail "the packages of changed code stopped for another reason"; }
echo "ok    code that changed after signing is not released"
