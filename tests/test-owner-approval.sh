#!/bin/bash
# Regression test: the check "Owner approval" asks for the maintainer when it
# should, and only says "not needed" when every changed file is free.
#
# It runs the first job of .github/workflows/owner-approval.yml as GitHub
# would, with a stand-in for the "gh" program that answers from files. It
# can't show that GitHub holds the second job for the maintainer: only a
# real pull request shows that.
#
# Needs bash and jq. Installs nothing.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
workflow="$root/.github/workflows/owner-approval.yml"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The script of the step "look", as it is written in the workflow.
awk '
    /^        id: look$/ { found = 1; next }
    found && /^        run: \|$/ { inside = 1; next }
    inside && /^          / { print substr($0, 11); next }
    inside && /^$/ { print ""; next }
    inside { exit }
' "$workflow" >"$work/look.sh"
if ! grep -q 'say success' "$work/look.sh"; then
    echo "FAIL  couldn't find the step \"look\" in $workflow"
    exit 1
fi

# The stand-in for gh. It answers from the folder $FAKE and writes down every
# status that the script sets.
mkdir "$work/bin"
cat >"$work/bin/gh" <<'EOF'
#!/bin/bash
set -euo pipefail
[ "$1" = api ] || exit 2
shift
path="" filter="" post="" state="" description=""
while [ $# -gt 0 ]; do
    case "$1" in
    -X) post="$2"; shift 2 ;;
    --jq) filter="$2"; shift 2 ;;
    -f)
        case "$2" in
        state=*) state="${2#state=}" ;;
        description=*) description="${2#description=}" ;;
        esac
        shift 2
        ;;
    *) path="$1"; shift ;;
    esac
done
answer() {
    [ -f "$1" ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
    if [ -n "$filter" ]; then jq -r "$filter" "$1"; else cat "$1"; fi
}
case "$path" in
repos/o/r/statuses/*)
    [ "$post" = POST ] || exit 2
    [ "${#description}" -le 140 ] || { echo "gh: the description is too long" >&2; exit 1; }
    echo "$state" >>"$FAKE/statuses"
    ;;
repos/o/r/pulls/*/files\?per_page=100\&page=*)
    number="${path#repos/o/r/pulls/}"
    number="${number%%/*}"
    [ -d "$FAKE/files-$number" ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
    page="$FAKE/files-$number/${path##*page=}.json"
    [ -f "$page" ] || echo '[]' >"$page"
    answer "$page"
    ;;
repos/o/r/pulls/*) answer "$FAKE/pull-${path##*/}.json" ;;
repos/o/r/commits/*/pulls\?per_page=100) answer "$FAKE/commit-pulls.json" ;;
repos/o/r/environments/owner-approval) answer "$FAKE/environment.json" ;;
*) echo "gh: the test doesn't know $path" >&2; exit 2 ;;
esac
EOF
chmod +x "$work/bin/gh"

sha=1111111111111111111111111111111111111111
failed=0
FAKE=""

# new_case: an empty stand-in with the environment set up as the guide says.
new_case() {
    FAKE="$(mktemp -d "$work/case.XXXXXX")"
    echo '[]' >"$FAKE/commit-pulls.json"
    echo '{"protection_rules":[{"type":"required_reviewers","prevent_self_review":false}]}' >"$FAKE/environment.json"
}

# pull NUMBER BASE [FILE...]: an open pull request that ends in $sha. A file
# written as "old>new" was renamed.
pull() {
    local number="$1" base="$2" page=1 list
    shift 2
    jq -n --argjson n "$number" --arg base "$base" --arg sha "$sha" --argjson files "$#" \
        '{number: $n, state: "open", head: {sha: $sha}, base: {ref: $base}, changed_files: $files}' \
        >"$FAKE/pull-$number.json"
    jq -s '.[0] + [.[1]]' "$FAKE/commit-pulls.json" "$FAKE/pull-$number.json" >"$FAKE/commit-pulls.tmp"
    mv "$FAKE/commit-pulls.tmp" "$FAKE/commit-pulls.json"
    mkdir "$FAKE/files-$number"
    list="$(printf '%s\n' "$@" | jq -R 'select(length > 0) | split(">") |
        if length == 2 then {filename: .[1], previous_filename: .[0]} else {filename: .[0]} end' | jq -s .)"
    while [ "$(jq length <<<"$list")" -gt 0 ]; do
        jq '.[:100]' <<<"$list" >"$FAKE/files-$number/$page.json"
        list="$(jq '.[100:]' <<<"$list")"
        page=$((page + 1))
    done
}

# expect WANTED TEXT: runs the step for pull request 1. WANTED is what the
# step must tell the next job: true, false, no-longer-current or "stopped".
expect() {
    local wanted="$1" text="$2" got statuses last
    : >"$FAKE/output"
    : >"$FAKE/statuses"
    if PATH="$work/bin:$PATH" FAKE="$FAKE" GH_TOKEN=x REPO=o/r NUMBER=1 HEAD_SHA="$sha" \
        RUN_URL=https://example.invalid/run GITHUB_OUTPUT="$FAKE/output" \
        bash "$work/look.sh" >"$FAKE/log" 2>&1; then
        got="$(sed -n 's/^needed=//p' "$FAKE/output")"
    else
        got=stopped
    fi
    statuses="$(paste -sd' ' "$FAKE/statuses")"
    last="${statuses##* }"
    if [ "$got" != "$wanted" ]; then
        echo "FAIL  $text: the answer was \"$got\", not \"$wanted\""
        sed 's/^/        /' "$FAKE/log"
        failed=1
    elif [ "${statuses%% *}" != pending ]; then
        echo "FAIL  $text: the status didn't start as pending ($statuses)"
        failed=1
    elif [ "$wanted" = false ] && [ "$last" != success ]; then
        echo "FAIL  $text: the status should end green ($statuses)"
        failed=1
    elif [ "$wanted" != false ] && grep -q success <<<"$statuses"; then
        echo "FAIL  $text: the status went green without the owner ($statuses)"
        failed=1
    elif [ "$wanted" = stopped ] && [ "$last" != error ]; then
        echo "FAIL  $text: the status should end as an error ($statuses)"
        failed=1
    fi
}

new_case; pull 1 main docs/guide.md
expect true "a guide page for main"

new_case; pull 1 v3 platform/docs/install.md platform/internal/hosts/firstrun.go platform/web/src/App.tsx
expect false "ordinary files for v3"

for file in \
    .github/workflows/platform.yml .github/dependabot.yml .claude/settings.json \
    CLAUDE.md platform/CLAUDE.md platform/web/CLAUDE.md docs/CODEOWNERS CONTRIBUTING.md SECURITY.md \
    platform/release/sign.sh platform/release/public-key platform/packaging/install.sh \
    platform/packaging/public-demo/wall platform/Dockerfile platform/.dockerignore platform/compose.yaml \
    platform/cmd/ibramenu-agent/main.go platform/cmd/ibramenu-release/main.go \
    platform/internal/agent/apps/install.go platform/internal/agent/trust/trust.go \
    platform/internal/hosts/install.sh \
    platform/catalogue/check.go platform/catalogue/apps/radarr/recipe.yaml platform/go.mod platform/go.sum; do
    new_case; pull 1 v3 platform/docs/install.md "$file"
    expect true "$file for v3"
done

# Names that only look like guarded ones.
new_case; pull 1 v3 docs/.github/notes.md platform/docs/release/notes.md platform/Dockerfile.md \
    platform/internal/agents/list.go platform/cmd/ibramenu/main.go platform/docs/CLAUDE.md.txt \
    platform/web/compose.yaml notes/.claude/x platform/internal/hosts/install.sh.go \
    platform/internal/hosts/install.go platform/docs/catalogue/apps.md platform/go.work \
    platform/web/go.mod platform/internal/catalogue/list.go
expect false "names that only look guarded"

new_case; pull 1 v3 "platform/internal/agent/link/link.go>platform/internal/link/link.go"
expect true "a file moved out of the agent"

new_case; pull 1 v3 "platform/docs/old.md>platform/release/new.sh"
expect true "a file moved into the release folder"

many=()
for i in $(seq 1 149); do many+=("platform/docs/page-$i.md"); done
new_case; pull 1 v3 "${many[@]}" platform/packaging/install.sh
expect true "a guarded file on the second page of the list"
new_case; pull 1 v3 "${many[@]}"
expect false "150 ordinary files"

new_case; pull 1 v3 platform/docs/install.md
jq '.changed_files = 3001' "$FAKE/pull-1.json" >"$FAKE/pull.tmp" && mv "$FAKE/pull.tmp" "$FAKE/pull-1.json"
expect true "more files than GitHub lists"

new_case; pull 1 v3 platform/docs/install.md; pull 2 main platform/docs/install.md
expect true "the same commit also goes into main in another pull request"

new_case; pull 1 v3 platform/docs/install.md; pull 2 v3 platform/release/sign.sh
expect true "the same commit has guarded files in another pull request"

new_case; pull 1 v3 platform/docs/install.md; pull 2 scratch platform/release/sign.sh
expect false "another pull request into a branch that isn't guarded"

new_case; pull 1 v3 platform/docs/install.md
jq '.head.sha = "2222222222222222222222222222222222222222"' "$FAKE/pull-1.json" >"$FAKE/pull.tmp" &&
    mv "$FAKE/pull.tmp" "$FAKE/pull-1.json"
expect no-longer-current "a push arrived while the check was starting"

new_case; pull 1 v3 platform/docs/install.md
jq '.state = "closed"' "$FAKE/pull-1.json" >"$FAKE/pull.tmp" && mv "$FAKE/pull.tmp" "$FAKE/pull-1.json"
expect no-longer-current "a closed pull request"

new_case; pull 1 main docs/guide.md
echo '{"protection_rules":[]}' >"$FAKE/environment.json"
expect stopped "the environment has no required reviewer"

new_case; pull 1 main docs/guide.md
rm "$FAKE/environment.json"
expect stopped "the environment doesn't exist"

new_case; pull 1 v3 platform/docs/install.md
rm -r "$FAKE/files-1"
expect stopped "GitHub doesn't answer with the list of files"

new_case; pull 1 v3 platform/docs/install.md
rm "$FAKE/commit-pulls.json"
expect stopped "GitHub doesn't answer with the commit's pull requests"

[ "$failed" -eq 0 ] && echo "ok    Owner approval asks when it should, and fails safe"
exit "$failed"
