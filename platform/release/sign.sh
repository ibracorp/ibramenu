#!/bin/bash
# Signs the agents of one release with the project's release key:
#
#   release/sign.sh 3.0.0-preview.3
#
# Run it on your own computer, in a copy of the code that is exactly what
# will be released. It builds the agents, asks for the private key without
# showing it, and prints a few lines to paste: the version, the commit that
# was signed, and one signature for each kind of processor. Those lines are
# not secret. Nothing is saved, committed or pushed here, so this needs no
# GitHub sign-in and no git name. The private key is not saved anywhere, and
# is never needed on GitHub: the release build makes the same agents again
# from the same commit and only accepts them when they match the signatures.
#
# release/take-signatures.sh turns the pasted lines into the files of the
# pull request that starts the release.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

version="${1:-}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$ ]] ||
    { echo "use: release/sign.sh VERSION, such as 3.0.0-preview.3 or 3.0.1"; exit 1; }
[ -f release/public-key ] ||
    { echo "release/public-key is missing. Make the key first: see release/README.md"; exit 1; }
if [ -n "$(git status --porcelain -- . 2>/dev/null)" ]; then
    echo "This folder has changes that are not in git, so the release build would not make the same agents."
    echo "Undo them first (git checkout -- . puts every file back):"; git status --short -- .; exit 1
fi
commit="$(git rev-parse HEAD)"

# A version that was published is never signed again. Before that, signing
# again is fine: the newest signatures replace the ones before.
published=0
git ls-remote --exit-code --tags origin "refs/tags/v$version" >/dev/null 2>&1 || published=$?
case "$published" in
    0) echo "Version $version is published already. A published version is never signed twice: choose the next number."; exit 1 ;;
    2) ;;
    *) echo "Couldn't ask GitHub whether $version is published already. Carrying on: the release build checks it again." ;;
esac
if git rev-parse -q --verify origin/v3 >/dev/null && ! git merge-base --is-ancestor "$commit" origin/v3; then
    echo "The code here ($(git rev-parse --short HEAD)) is not part of the v3 branch as this computer knows it."
    echo "Get the newest code first, then run this again:  git checkout v3 && git pull"
    exit 1
fi

# What this signature will allow onto people's servers, compared with the
# release before. Only a list of files: read the changes on GitHub.
previous="$(git describe --tags --abbrev=0 --match 'v3.*' "$commit" 2>/dev/null || true)"
if [ -n "$previous" ]; then
    changed="$(git diff --stat "$previous" "$commit" -- cmd/ibramenu-agent internal/agent catalogue go.mod go.sum release/build-agents.sh release/public-key)"
    if [ -n "$changed" ]; then
        echo "Files of the agent that changed since ${previous#v}:"
        echo "$changed"
    else
        echo "No file of the agent changed since ${previous#v}. Only the version number in it is new."
    fi
    echo
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
echo "Building the agents for $version from commit $(git rev-parse --short HEAD) ..."
release/build-agents.sh "$version" "$work"
for arch in amd64 arm64; do
    echo "  $arch  sha256 $(sha256sum "$work/ibramenu-agent-linux-$arch" | cut -d' ' -f1)"
done

read -rsp "Paste the private release key from your password manager, then press Enter (it is not shown): " IBRAMENU_RELEASE_KEY
echo
export IBRAMENU_RELEASE_KEY
if ! mine="$(go run ./cmd/ibramenu-release public -)"; then
    unset IBRAMENU_RELEASE_KEY
    echo "That is not a release key. Nothing was signed."; exit 1
fi
grep -qxF "$mine" <(tr -d ' \t\r' <release/public-key) ||
    { unset IBRAMENU_RELEASE_KEY; echo "That key is not the one in release/public-key. Nothing was signed."; exit 1; }
for arch in amd64 arm64; do
    go run ./cmd/ibramenu-release sign - "$version" "$arch" "$work/ibramenu-agent-linux-$arch"
done
unset IBRAMENU_RELEASE_KEY

mkdir -p "$work/signatures/$version"
mv "$work"/*.sig "$work/signatures/$version/"
# The same check that the release build makes.
go run ./cmd/ibramenu-release attach release/public-key "$work/signatures" "$version" "$work" >/dev/null

echo
echo "Signed. Nothing was saved on this computer. Copy the four lines between the dashes and paste"
echo "them where the release is being prepared. They are not secret."
echo
echo "--------------------------------------------------------------------------------"
echo "ibramenu-signatures $version"
echo "commit $commit"
for arch in amd64 arm64; do
    # One plain line each, so that no chat or mail program can change a quote mark in it.
    echo "$arch $(base64 -w0 <"$work/signatures/$version/ibramenu-agent-linux-$arch.sig")"
done
echo "--------------------------------------------------------------------------------"
