#!/bin/sh
# Prints the names that the image of one version is published under, one on
# a line:  release/image-tags.sh VERSION [FILE WITH THE OTHER PUBLISHED VERSIONS]
#
#   3.0.0-preview.3   3.0.0-preview.3, preview
#   3.0.0             3.0.0, 3.0, 3, latest, preview
#
# "preview" follows every release, previews and full ones, so that people
# who installed a preview arrive at 3.0.0 with the update they already know.
#
# No name ever moves back to an older version. With the file, which has one
# version on a line, a version that is older than one of them gets only its
# own name and the names that it is still the newest for: 3.0.1 published
# after 3.1.0 gets "3.0.1" and "3.0", and a preview published after a newer
# full release gets only its own name.
set -eu

version="${1:?use: release/image-tags.sh VERSION [FILE WITH THE OTHER PUBLISHED VERSIONS]}"
others="${2:-/dev/null}"
is_version() { printf '%s\n' "$1" | grep -Eq '^3\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$'; }
is_version "$version" ||
    { echo "\"$version\" is not a version of IBRAMENU 3, such as 3.0.0-preview.3 or 3.0.1" >&2; exit 1; }

# A key that sorts like the versions do: a preview comes before its full release.
key() {
    case "$1" in
        *-preview.*) echo "${1%-preview.*}.0.${1##*-preview.}" ;;
        *) echo "$1.1.0" ;;
    esac
}
# newest_of PATTERN: true when no other published version that matches is newer.
newest_of() {
    mine="$(key "$version")"
    while read -r other; do
        [ -n "$other" ] && [ "$other" != "$version" ] || continue
        is_version "$other" || continue
        printf '%s\n' "$other" | grep -Eq "$1" || continue
        theirs="$(key "$other")"
        [ "$(printf '%s\n%s\n' "$mine" "$theirs" | sort -V | tail -1)" = "$mine" ] || return 1
    done <"$others"
    return 0
}

echo "$version"
case "$version" in
    *-preview.*) ;;
    *)
        minor="${version%.*}"
        major="${version%%.*}"
        full='^[0-9]+\.[0-9]+\.[0-9]+$'
        if newest_of "^$(printf '%s' "$minor" | sed 's/\./\\./g')\\.[0-9]+\$"; then echo "$minor"; fi
        if newest_of "^$major\\.[0-9]+\\.[0-9]+\$"; then echo "$major"; fi
        if newest_of "$full"; then echo latest; fi
        ;;
esac
if newest_of '.'; then echo preview; fi
