#!/bin/bash
# Prints the versions that are signed and wait to be released, one on a
# line with the commit that was signed:  release/waiting.sh
#
#   3.0.0-preview.3 0123456789abcdef0123456789abcdef01234567
#
# A version waits when release/signatures/VERSION/ has a file "commit" and
# no tag vVERSION exists on GitHub yet. Versions that were signed the older
# way, without that file, are not listed: they are released by making the
# tag (release/README.md).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

tags="$(git ls-remote --tags origin 'refs/tags/v3.*' | sed 's#.*refs/tags/##')" ||
    { echo "Couldn't read the tags from GitHub." >&2; exit 1; }
for file in release/signatures/*/commit; do
    [ -f "$file" ] || continue
    version="$(basename "$(dirname "$file")")"
    [[ "$version" =~ ^3\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$ ]] ||
        { echo "release/signatures/$version is not named after a version of IBRAMENU 3." >&2; exit 1; }
    grep -qxF "v$version" <<<"$tags" && continue
    commit="$(tr -d ' \t\r\n' <"$file")"
    [[ "$commit" =~ ^[0-9a-f]{40}$ ]] ||
        { echo "release/signatures/$version/commit must hold one whole commit, 40 letters and digits." >&2; exit 1; }
    echo "$version $commit"
done
