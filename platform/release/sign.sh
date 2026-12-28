#!/bin/bash
# Signs the agents of one release with the project's release key:
#
#   release/sign.sh 3.0.0-preview.1
#
# Run it on your own computer, in a copy of the code that is exactly what
# will be released. It builds the agents, asks for the private key without
# showing it, and writes two small signature files to
# release/signatures/VERSION/. Those are not secret, and go into the
# repository. The private key is not saved anywhere, and is never needed on
# GitHub: the release build makes the same agents again and only accepts
# them when they match these signatures.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

version="${1:-}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$ ]] ||
    { echo "use: release/sign.sh VERSION, such as 3.0.0-preview.1 or 3.0.1"; exit 1; }
[ -f release/public-key ] ||
    { echo "release/public-key is missing. Make the key first: see release/README.md"; exit 1; }
[ ! -e "release/signatures/$version" ] ||
    { echo "Version $version is signed already. A released version is never signed twice: choose the next number."; exit 1; }
if [ -n "$(git status --porcelain -- . 2>/dev/null)" ]; then
    echo "This folder has changes that are not in git, so the release build would not make the same agents."
    echo "Commit or undo them first:"; git status --short -- .; exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
echo "Building the agents for $version ..."
release/build-agents.sh "$version" "$work"

read -rsp "Paste the private release key from your password manager, then press Enter (it is not shown): " IBRAMENU_RELEASE_KEY
echo
export IBRAMENU_RELEASE_KEY
if ! mine="$(go run ./cmd/ibramenu-release public -)"; then
    echo "That is not a release key. Nothing was signed."; exit 1
fi
grep -qxF "$mine" <(tr -d ' \t\r' <release/public-key) ||
    { echo "That key is not the one in release/public-key. Nothing was signed."; exit 1; }
for arch in amd64 arm64; do
    go run ./cmd/ibramenu-release sign - "$version" "$arch" "$work/ibramenu-agent-linux-$arch"
done
unset IBRAMENU_RELEASE_KEY

mkdir -p "$work/signatures/$version"
mv "$work"/*.sig "$work/signatures/$version/"
# The same check that the release build makes.
go run ./cmd/ibramenu-release attach release/public-key "$work/signatures" "$version" "$work"
mkdir -p release/signatures
mv "$work/signatures/$version" "release/signatures/$version"

echo
echo "Signed. The signatures are in release/signatures/$version/ and belong in the repository:"
echo "  git checkout -b sign-$version"
echo "  git add release/signatures/$version && git commit -m \"Sign the agents of $version\""
echo "  git push -u origin sign-$version     # then open a pull request into v3"
