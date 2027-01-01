#!/bin/sh
# Points the download commands of the guide at a release that was published:
#   release/name-in-guide.sh VERSION      such as 3.0.0-preview.3
#
# The guide tells people to download install.sh, proxmox-install.sh and
# compose.yaml and to run them, some of them as root. Those commands name one
# published version, never a branch, so that a change only reaches people
# with a release. Run this after a release is published and its files are
# attached, and open a pull request with what it changed. docs/docs_test.go
# checks that every command names the same version.
#
# It changes the pages in this folder and below, and the README at the top
# of the repository where that is the copy to change (the README is kept on
# the main branch: make the same change there).
set -eu
cd "$(dirname "$0")/.."

version="${1:?use: release/name-in-guide.sh VERSION}"
version="${version#v}"
printf '%s\n' "$version" | grep -Eq '^3\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$' ||
    { echo "\"$version\" is not a version of IBRAMENU 3, such as 3.0.0-preview.3" >&2; exit 1; }
# Where the releases are downloaded. Only tests set this.
downloads="${IBRAMENU_DOWNLOADS:-https://github.com/ibracorp/ibramenu/releases/download}"

# The commands must work the moment the guide shows them, so the release
# has to be there, with the three files attached.
sums="$(curl -fsSL --retry 2 "$downloads/v$version/SHA256SUMS")" ||
    { echo "Nothing was changed: couldn't read the checksums of $version. Is the release published, and did the job \"programs\" finish?" >&2; exit 1; }
for name in install.sh proxmox-install.sh compose.yaml; do
    printf '%s\n' "$sums" | grep -q " $name\$" ||
        { echo "Nothing was changed: the release $version has no $name attached. They are attached from 3.0.0-preview.3 on." >&2; exit 1; }
done

release="https://github.com/ibracorp/ibramenu/releases/download"
raw="https://raw.githubusercontent.com/ibracorp/ibramenu"
for page in ../README.md ./*.md docs/*.md; do
    [ -f "$page" ] || continue
    sed -i -E \
        -e "s#$raw/v3[^/ ]*/platform/packaging/(install\.sh|proxmox-install\.sh)#$release/v$version/\1#g" \
        -e "s#$raw/v3[^/ ]*/platform/release/(compose\.yaml)#$release/v$version/\1#g" \
        -e "s#$release/v3[^/ ]*/(install\.sh|proxmox-install\.sh|compose\.yaml)#$release/v$version/\1#g" \
        -e "s#$raw/v3[^/ ]*/platform/#$raw/v$version/platform/#g" \
        "$page"
done
echo "The guide's download commands now name $version. Changed:"
git status --short -- ../README.md . 2>/dev/null | sed 's/^/  /' || true
