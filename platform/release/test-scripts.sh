#!/bin/bash
# Tests the scripts that sign and prepare a release, with a key that is made
# here and thrown away:  release/test-scripts.sh
#
# It signs a version in a scratch copy of the code the way the owner does,
# takes the pasted lines the way the pull request is made, and checks what
# must be refused. Needs Go and git, no Docker, and publishes nothing.
# release/rehearse.sh covers the image and the packages.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
checks=0
fails=0
pass() { checks=$((checks + 1)); echo "  ok    $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -z "${2:-}" ] || echo "$2" | sed 's/^/        /'; }
# says WHAT TEXT COMMAND...: the command fails or not, and its output holds TEXT.
says() { local what=$1 text=$2 out; shift 2; out="$("$@" 2>&1)"; if grep -qF -- "$text" <<<"$out"; then pass "$what"; else fail "$what" "$out"; fi; }

echo "The names of the image"
names() { printf '%s\n' $2 >"$work/others"; release/image-tags.sh "$1" "$work/others" 2>&1 | paste -sd' '; }
expect() { local got; got="$(names "$1" "$2")"; if [ "$got" = "$3" ]; then pass "$1 after [$2] is named: $3"; else fail "$1 after [$2] is named: $3" "got: $got"; fi; }
expect 3.0.0-preview.3 "3.0.0-preview.1 3.0.0-preview.2" "3.0.0-preview.3 preview"
expect 3.0.0 "3.0.0-preview.2 3.0.0-preview.10" "3.0.0 3.0 3 latest preview"
expect 3.0.1 "3.0.0 3.1.0" "3.0.1 3.0"
expect 3.0.10 "3.0.9 3.0.2" "3.0.10 3.0 3 latest preview"
expect 3.1.0-preview.1 "3.0.0 3.0.1" "3.1.0-preview.1 preview"
expect 3.0.0-preview.10 "3.0.0" "3.0.0-preview.10"
says "a version of IBRAMENU 2 gets no name" "not a version of IBRAMENU 3" release/image-tags.sh 2.5.1

echo "The release notes"
cat >"$work/changes.md" <<'END'
# What changed

## Not released yet

- **New thing.** [Guide](docs/update.md#update-ibramenu) and [elsewhere](https://example.org/docs/x).

## 3.0.0-preview.2

1 January 2027.

- Older thing, see [the notes](PREVIEW.md).

## 3.0.0-preview.1

- First.
END
says "a version without a heading gets the lines that are not released yet" "**New thing.**" release/notes.sh 3.0.0-preview.3 "$work/changes.md"
says "links into the guide point at the pages of that version" "](https://github.com/ibracorp/ibramenu/blob/v3.0.0-preview.3/platform/docs/update.md#update-ibramenu)" release/notes.sh 3.0.0-preview.3 "$work/changes.md"
says "other links stay as they are" "](https://example.org/docs/x)" release/notes.sh 3.0.0-preview.3 "$work/changes.md"
out="$(release/notes.sh 3.0.0-preview.2 "$work/changes.md")"
if [ "$(head -1 <<<"$out")" = "1 January 2027." ] && ! grep -q "First\|New thing" <<<"$out" && grep -qF "blob/v3.0.0-preview.2/platform/PREVIEW.md" <<<"$out"; then
    pass "a version with a heading gets its own lines only"; else fail "a version with a heading gets its own lines only" "$out"; fi
here="$PWD"
says "a changelog that is named from another folder is found there, as the release workflow names it" "**New thing.**" \
    sh -c 'cd "$1" && "$2/release/notes.sh" 3.0.0-preview.3 changes.md' - "$work" "$here"
says "a changelog without such lines is refused" "has no lines" release/notes.sh 3.0.0-preview.3 /dev/null

echo "Signing, in a scratch copy of the code"
# A repository of its own, so that nothing here touches the real one.
code="$work/code"
mkdir -p "$code/platform"
tar -c --exclude=./bin --exclude=./data --exclude=./web/node_modules --exclude=./web/dist/assets . | tar -x -C "$code/platform"
git init -q -b v3 "$code"
g() { git -C "$code" -c user.name=test -c user.email=test@example.org -c push.negotiate=false "$@"; }
# A comment would not change the program that is built, so a text it prints is changed.
change_agent() {
    sed -i "s/use: ibramenu-agent /use: ibramenu-agent $1 /" "$code/platform/cmd/ibramenu-agent/main.go"
    grep -q "use: ibramenu-agent $1 " "$code/platform/cmd/ibramenu-agent/main.go" || { echo "this test no longer changes the agent's code"; exit 1; }
}
go run ./cmd/ibramenu-release keygen "$work/key" >"$code/platform/release/public-key" || { echo "couldn't make a key"; exit 1; }
go run ./cmd/ibramenu-release keygen "$work/other-key" >/dev/null
rm -rf "$code/platform/release/signatures/3.0.0-preview.998" "$code/platform/release/signatures/3.0.0-preview.999"
g add -A . && g commit -qm "The release before"
git init -q --bare "$work/origin.git"
g remote add origin "$work/origin.git"
g tag v3.0.0-preview.998
g push -q origin v3 v3.0.0-preview.998 && g fetch -q origin
sign() { (cd "$code/platform" && release/sign.sh "$@"); }
take() { (cd "$code/platform" && release/take-signatures.sh); }

says "a version that is published is not signed again" "is published already" sign 3.0.0-preview.998 <"$work/key"
change_agent changed
says "code with changes that are not in git is not signed" "changes that are not in git" sign 3.0.0-preview.999 <"$work/key"
g commit -qam "Change the agent"
says "a commit that is not on v3 is not signed" "not part of the v3 branch" sign 3.0.0-preview.999 <"$work/key"
g push -q origin v3 && g fetch -q origin
says "another key than the project's signs nothing" "not the one in release/public-key" sign 3.0.0-preview.999 <"$work/other-key"
says "something that is no key signs nothing" "Nothing was signed" sign 3.0.0-preview.999 <<<"not a key"
signed="$(sign 3.0.0-preview.999 <"$work/key" 2>&1)"
commit="$(g rev-parse HEAD)"
block="$(sed -n '/^ibramenu-signatures /,/^arm64 /p' <<<"$signed")"
if [ "$(wc -l <<<"$block")" = 4 ] && grep -qx "commit $commit" <<<"$block"; then pass "signing prints four lines to paste, with the commit"
else fail "signing prints four lines to paste, with the commit" "$signed"; fi
if grep -q "cmd/ibramenu-agent/main.go" <<<"$signed"; then pass "it lists the files of the agent that changed since the release before"
else fail "it lists the files of the agent that changed since the release before" "$signed"; fi
if ! grep -qF "$(cat "$work/key")" <<<"$signed" && ! grep -qi "PRIVATE" <<<"$block"; then pass "the private key is in none of it"
else fail "the private key is in none of it"; fi
[ -z "$(g status --porcelain)" ] && [ "$(g rev-parse HEAD)" = "$commit" ] && [ "$(g branch --show-current)" = v3 ] &&
    pass "signing saves, commits and pushes nothing" || fail "signing saves, commits and pushes nothing" "$(g status --short)"

echo "Taking the pasted lines"
sigs="$code/platform/release/signatures/3.0.0-preview.999"
says "lines with a cut-off signature are refused" "must be exactly the one that was signed" take <<<"$(sed 's/^\(amd64 .\{40\}\).*/\1/' <<<"$block")"
says "lines with a signature for another program are refused" "must be exactly the one that was signed" take <<<"$(sed "s/^arm64 .*/arm64 $(sed -n 's/^amd64 //p' <<<"$block")/" <<<"$block")"
says "lines without the commit are refused" "Couldn't find the line \"commit\"" take <<<"$(grep -v '^commit' <<<"$block")"
says "lines for the commit before are refused" "must be exactly the one that was signed" take <<<"$(sed "s/^commit .*/commit $(g rev-parse HEAD~1)/" <<<"$block")"
says "pasted text with a private key in it is refused" "no longer safe" take <<<"$block
$(cat "$work/key")"
[ ! -e "$sigs" ] && pass "and none of those wrote a file" || fail "and none of those wrote a file" "$(ls "$sigs")"
# As a chat shows them: quoted, indented, with Windows line ends and other words around.
says "the lines are taken from the middle of a message" "Saved release/signatures/3.0.0-preview.999/" take <<<"Here they are:
$(sed 's/^/  > /; s/$/\r/' <<<"$block")
Thanks"
if [ "$(ls "$sigs" | paste -sd' ')" = "commit ibramenu-agent-linux-amd64.sig ibramenu-agent-linux-arm64.sig" ] && [ "$(cat "$sigs/commit")" = "$commit" ]; then
    pass "three files are written: two signatures and the commit"; else fail "three files are written: two signatures and the commit" "$(ls "$sigs" 2>&1)"; fi
g add -A . && g commit -qm "Sign 3.0.0-preview.999" && g push -q origin v3
says "the version is listed as waiting to be released" "3.0.0-preview.999 $commit" "$code/platform/release/waiting.sh"

echo "Between signing and publishing"
change_agent again
g commit -qam "Change the agent again" && g push -q origin v3
says "the agent may change on v3 afterwards: the signed commit still fits" "signed" "$code/platform/release/check-signatures.sh" 3.0.0-preview.999
rm "$sigs/commit"
says "without the commit, the signatures no longer fit the newest code" "must be exactly the one that was signed" "$code/platform/release/check-signatures.sh" 3.0.0-preview.999
g checkout -q -- . 
says "signing again before publishing is allowed" "ibramenu-signatures 3.0.0-preview.999" sign 3.0.0-preview.999 <"$work/key"
g tag v3.0.0-preview.999 "$commit" && g push -q origin v3.0.0-preview.999
# Only this test's own version is looked at: the code may hold a real version that
# is signed and waits for its release, which has no tag in this scratch copy.
waits="$("$code/platform/release/waiting.sh" 2>&1)" && ! grep -q '^3\.0\.0-preview\.999 ' <<<"$waits" &&
    pass "once its tag exists, the version no longer waits" || fail "once its tag exists, the version no longer waits" "$waits"
says "and its signatures can't be replaced" "published already" take <<<"$block"

echo "A branch at the signed commit"
# A stand-in for gh that answers as GitHub does, and writes down what it was asked.
mkdir -p "$work/bin"
cat >"$work/bin/gh" <<'END'
#!/bin/sh
echo "$*" >>"$GH_ASKED"
case "$*" in
    *branches-where-head*) [ -n "${GH_HEADS:-}" ] && echo "$GH_HEADS"; exit 0 ;;
    *"-X POST"*git/refs*) [ "${GH_MAKE:-yes}" = yes ] ;;
    *"-X PATCH"*git/refs/heads/*) [ "${GH_MOVE:-no}" = yes ] ;;
    *) exit 1 ;;
esac
END
chmod +x "$work/bin/gh"
sha=0123456789abcdef0123456789abcdef01234567
name_commit() { : >"$work/asked"; PATH="$work/bin:$PATH" GH_ASKED="$work/asked" GITHUB_REPOSITORY=example/ibramenu release/name-commit.sh "$@"; }
out="$(GH_HEADS=v3 name_commit 3.0.0-preview.999 "$sha" 2>&1)"
if grep -q "is named by the branch v3" <<<"$out" && ! grep -q "git/refs" "$work/asked"; then
    pass "a commit that a branch ends at is left alone"; else fail "a commit that a branch ends at is left alone" "$out"; fi
out="$(name_commit 3.0.0-preview.999 "$sha" 2>&1)"
if grep -q "Made the branch release-3.0.0-preview.999" <<<"$out" && grep -q "ref=refs/heads/release-3.0.0-preview.999 -f sha=$sha" "$work/asked"; then
    pass "without one, the branch release-VERSION is made there"; else fail "without one, the branch release-VERSION is made there" "$out"; fi
out="$(GH_MAKE=no GH_MOVE=yes name_commit 3.0.0-preview.999 "$sha" 2>&1)"
if grep -q "Moved the branch release-3.0.0-preview.999" <<<"$out"; then
    pass "a branch from an earlier signing is moved"; else fail "a branch from an earlier signing is moved" "$out"; fi
if out="$(GH_MAKE=no name_commit 3.0.0-preview.999 "$sha" 2>&1)"; then fail "a refusal stops the release before anything is built" "$out"
elif grep -q "git push origin $sha:refs/heads/release-3.0.0-preview.999" <<<"$out"; then pass "a refusal stops the release before anything is built, and says what to do"
else fail "a refusal stops the release before anything is built, and says what to do" "$out"; fi
says "half a commit is refused" "is not a whole commit" name_commit 3.0.0-preview.999 0123abc

echo
if [ "$fails" -gt 0 ]; then echo "FAILED: $fails of $checks checks"; exit 1; fi
echo "ok    signing and preparing a release: $checks checks"
