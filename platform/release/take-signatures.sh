#!/bin/bash
# Turns the lines that release/sign.sh printed into the files that start a
# release:
#
#   release/take-signatures.sh <pasted-lines.txt
#
# It needs no key. It reads the version, the commit and the two signatures,
# builds the agents again from that commit, and only when the signatures fit
# them writes release/signatures/VERSION/ with three files: one signature
# for each kind of processor, and "commit", which names the commit that was
# signed. A pull request with that folder, merged into v3, makes GitHub
# prepare the release as a draft (release/README.md).
#
# Lines around the pasted ones, spaces in front and Windows line ends are
# ignored, so a whole chat message can be given as it is.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

stop() { echo "$1" >&2; exit 1; }
pasted="$(tr -d '\r' | sed 's/^[[:space:]>]*//; s/[[:space:]]*$//')"

version="$(sed -n 's/^ibramenu-signatures \([^ ]*\)$/\1/p' <<<"$pasted")"
commit="$(sed -n 's/^commit \([^ ]*\)$/\1/p' <<<"$pasted")"
[ -n "$version" ] && [ "$(wc -l <<<"$version")" = 1 ] ||
    stop "Couldn't find the line that starts with \"ibramenu-signatures\" once. Paste all four lines that release/sign.sh printed."
[[ "$version" =~ ^3\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$ ]] ||
    stop "\"$version\" is not a version of IBRAMENU 3, such as 3.0.0-preview.3"
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] ||
    stop "Couldn't find the line \"commit\" with the whole commit. Paste all four lines that release/sign.sh printed."
if grep -qi private <<<"$pasted"; then
    stop "The pasted text holds the word PRIVATE. If the private key was pasted anywhere, it is no longer safe: make a new key (release/README.md, \"The key may have leaked\")."
fi

published=0
git ls-remote --exit-code --tags origin "refs/tags/v$version" >/dev/null 2>&1 || published=$?
[ "$published" != 0 ] || stop "Version $version is published already. A published version is never replaced: choose the next number."

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/$version"
for arch in amd64 arm64; do
    line="$(sed -n "s/^$arch \([A-Za-z0-9+/=]*\)\$/\1/p" <<<"$pasted")"
    [ -n "$line" ] && [ "$(wc -l <<<"$line")" = 1 ] || stop "Couldn't find the signature line for $arch once."
    base64 -d <<<"$line" >"$work/$version/ibramenu-agent-linux-$arch.sig" 2>/dev/null ||
        stop "The signature line for $arch is cut off or changed. Copy it again, whole."
done
echo "$commit" >"$work/$version/commit"

# The signatures must fit the agents that this commit builds, or nothing is written.
release/check-signatures.sh "$version" "$work"

rm -rf "release/signatures/$version"
mkdir -p release/signatures
mv "$work/$version" "release/signatures/$version"
echo "Saved release/signatures/$version/. Open a pull request with that folder into v3."
