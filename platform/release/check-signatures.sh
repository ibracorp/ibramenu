#!/bin/bash
# Checks the signatures of one version against the agents that the code
# builds:  release/check-signatures.sh VERSION [SIGNATURE FOLDER]
#
# The signatures are in SIGNATURE FOLDER/VERSION/, which is
# release/signatures without the argument. When that folder has a file
# "commit", the agents are built from the commit it names: that is the code
# that was signed and that the release is built from, so the v3 branch may
# move on between signing and publishing. Without the file they are built
# from the code as it is here, which is how releases were made up to
# 3.0.0-preview.2.
#
# Needs Go and git, and no key. With a third argument, the agents and their
# signatures are left in that folder.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

version="${1:?use: release/check-signatures.sh VERSION [SIGNATURE FOLDER] [OUTPUT FOLDER]}"
signatures="$(cd "${2:-release/signatures}" && pwd)"
[ -d "$signatures/$version" ] || { echo "Version $version has no signatures in $signatures." >&2; exit 1; }

work="$(mktemp -d)"
cleanup() {
    [ ! -d "$work/code" ] || git worktree remove --force "$work/code" >/dev/null 2>&1 || true
    rm -rf "$work"
}
trap cleanup EXIT
out="${3:-$work/agents}"

if [ -f "$signatures/$version/commit" ]; then
    commit="$(tr -d ' \t\r\n' <"$signatures/$version/commit")"
    [[ "$commit" =~ ^[0-9a-f]{40}$ ]] ||
        { echo "release/signatures/$version/commit must hold one whole commit, 40 letters and digits." >&2; exit 1; }
    # GitHub's checks only have the newest commit, so this one is fetched by itself.
    git cat-file -e "$commit^{commit}" 2>/dev/null || git fetch -q --depth 1 origin "$commit" ||
        { echo "Couldn't find the commit $commit that version $version was signed at." >&2; exit 1; }
    git worktree add -q --detach "$work/code" "$commit"
    prefix="$(git rev-parse --show-prefix)"
    "$work/code/${prefix}release/build-agents.sh" "$version" "$out"
    public="$work/code/${prefix}release/public-key"
    echo "Agents of $version, built from the commit that was signed, ${commit:0:7}:"
else
    release/build-agents.sh "$version" "$out"
    public=release/public-key
    echo "Agents of $version, built from the code as it is here:"
fi
go run ./cmd/ibramenu-release attach "$public" "$signatures" "$version" "$out"
