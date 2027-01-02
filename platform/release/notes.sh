#!/bin/sh
# Prints the release notes of one version from the changelog:
#   release/notes.sh VERSION [CHANGELOG]
#
# They are the lines under the heading "## VERSION". While the changelog has
# no such heading yet, they are the lines under "## Not released yet", which
# is what the version will hold. It fails when neither has any line.
#
# Links into the guide are made whole, and point at the pages as they are in
# that version, because a release page is not inside the repository.
set -eu
version="${1:?use: release/notes.sh VERSION [CHANGELOG]}"
# A changelog that is named is looked for from the folder of the caller, and
# not from this one: the release workflow names the one of the signed commit.
case "${2:-}" in
    "") changelog="$(cd "$(dirname "$0")/.." && pwd)/CHANGELOG.md" ;;
    /*) changelog="$2" ;;
    *) changelog="$PWD/$2" ;;
esac
[ -r "$changelog" ] || { echo "There is no changelog at $changelog." >&2; exit 1; }

section() { # section HEADING: the lines under "## HEADING", up to the next "## "
    awk -v heading="## $1" '
        $0 == heading { inside = 1; next }
        inside && /^## / { exit }
        inside { print }
    ' "$changelog" | sed -e '/./,$!d' | awk '{ lines[NR] = $0 } /./ { last = NR } END { for (i = 1; i <= last; i++) print lines[i] }'
}

notes="$(section "$version")"
[ -n "$notes" ] || notes="$(section "Not released yet")"
[ -n "$notes" ] || { echo "$changelog has no lines under \"## $version\" or \"## Not released yet\"." >&2; exit 1; }
pages="https://github.com/ibracorp/ibramenu/blob/v$version/platform"
printf '%s\n' "$notes" | sed -E "s#\\]\\((docs/|PREVIEW\\.md|README\\.md|CHANGELOG\\.md|release/)#]($pages/\\1#g"
