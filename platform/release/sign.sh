#!/bin/bash
# Signs the agents of one release with the project's release key:
#
#   release/sign.sh 3.0.0-preview.1
#
# Run it on your own computer, in a copy of the code that is exactly what
# will be released. It builds the agents, asks for the private key without
# showing it, and writes two small signature files to
# release/signatures/VERSION/. Those are not secret, and go into the
# repository: the script commits them on a new branch, and you push it. The private key is not saved anywhere, and is never needed on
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
[ -n "$(git config user.name)" ] && [ -n "$(git config user.email)" ] || {
    echo "git does not know who you are yet, so it could not save the signatures. Tell it once, then run this again:"
    echo "  git config --global user.name \"YOUR-GITHUB-NAME\""
    echo "  git config --global user.email \"YOUR-GITHUB-NAME@users.noreply.github.com\""
    exit 1
}
branch="sign-$version"
! git show-ref --quiet "refs/heads/$branch" ||
    { echo "A branch named $branch exists already, from an earlier try. Remove it with: git branch -D $branch"; exit 1; }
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


git switch -q -c "$branch"
git add "release/signatures/$version"
git commit -q -m "Sign the agents of $version"

echo
echo "Signed, and saved on the new branch $branch. The signatures are not secret. Send them to GitHub with:"
echo "  git push -u origin $branch"
echo "Then open a pull request from $branch into v3."
