#!/bin/bash
# Regression test: ibraupdate downloads the new version first and swaps it in
# after, so a failed download leaves the working menu in place. It also keeps
# the Docker network, and it can be reached from the published version 2.5.
#
# Needs bash and git. Runs the real scripts in a temporary folder with the
# system commands replaced, and changes nothing on this machine.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

menu="$work/opt/ibracorp/ibramenu"
mkdir -p "$work/bin" "$work/opt/ibracorp"
for name in apt docker gem mdless systemd-detect-virt; do
    printf '#!/bin/bash\nexit 0\n' >"$work/bin/$name"
done
# shellcheck disable=SC2016
printf '#!/bin/bash\nexec "$@"\n' >"$work/bin/sudo"
chmod +x "$work/bin"/*

failed=0
fail() {
    echo "FAIL  $1"
    failed=1
}
commit() {
    git -C "$1" init -q -b main
    git -C "$1" add -A
    git -C "$1" -c user.name=test -c user.email=test@example.test commit -qm test
}
in_sandbox() {
    sed -i -e "s|/opt/ibracorp/ibramenu|$menu|g" \
        -e "s|https://github.com/ibracorp/ibramenu.git|$work/new|g" "$@"
}
update() {
    env PATH="$work/bin:$PATH" IBRAMENU_INSTALL_ROOT="$menu" IBRAMENU_CLONE_SOURCE="$1" \
        bash "$menu/ibraupdate.sh" 2>&1
}

# What people download: the files of this version, as a repository.
mkdir "$work/new"
cp -R "$repo_root"/ibra*.sh "$repo_root/.profile" "$repo_root/version" "$repo_root/MenuOptions" "$work/new/"
in_sandbox "$work/new"/ibra*.sh
commit "$work/new"
new_version="$(cat "$repo_root/version")"

# 1. From the published version 2.5, with its own updater.
if ! git -C "$repo_root" rev-parse -q --verify 'refs/tags/2.5^{commit}' >/dev/null; then
    git -C "$repo_root" fetch -q --depth 1 origin tag 2.5 2>/dev/null || true
fi
if git -C "$repo_root" rev-parse -q --verify 'refs/tags/2.5^{commit}' >/dev/null; then
    mkdir -p "$menu"
    git -C "$repo_root" archive 2.5 | tar -x -C "$menu"
    in_sandbox "$menu"/ibra*.sh
    [ "$(cat "$menu/version")" = 2.5 ] || fail "the starting point is not version 2.5"
    echo mynet | env PATH="$work/bin:$PATH" bash "$menu/ibraupdate.sh" >"$work/log" 2>&1 ||
        { fail "the updater of version 2.5 stops with an error"; tail -5 "$work/log"; }
    [ "$(cat "$menu/version")" = "$new_version" ] || fail "updating from 2.5 does not install $new_version"
    grep -qx 'dockernet=mynet' "$menu/.profile" || fail "updating from 2.5 loses the network name"
    grep -q 'update_ibramenu' "$menu/ibraupdate.sh" || fail "updating from 2.5 does not bring the new updater"
    echo "ok    version 2.5 updates to $new_version with its own updater"
else
    echo "skip  the tag 2.5 is not available here, so the update from the published version was not tried"
    git clone -q "$work/new" "$menu"
    sed -i 's/^dockernet=.*/dockernet=mynet/' "$menu/.profile"
fi

# 2. The download fails: nothing changes.
echo "kept" >"$menu/marker"
if output="$(update "$work/not-there" </dev/null)"; then
    fail "a failed download is reported as a success"
fi
grep -q "Your menu still works" <<<"$output" || fail "a failed download is not explained: $output"
[ -f "$menu/marker" ] && [ -x "$menu/ibramenu.sh" ] || fail "a failed download removes the menu"
grep -qx 'dockernet=mynet' "$menu/.profile" || fail "a failed download changes the network name"
[ ! -e "$menu.new" ] && [ ! -e "$menu.old" ] || fail "a failed download leaves folders behind"

# 3. A download that is not IBRAMENU is refused too.
mkdir "$work/empty"
echo "nothing" >"$work/empty/file"
commit "$work/empty"
update "$work/empty" </dev/null >/dev/null && fail "a download without the menu in it is accepted"
[ -f "$menu/marker" ] || fail "a download without the menu in it replaces the menu"

# 4. The download works: new files, same network, no question.
output="$(update "$work/new" </dev/null)" || fail "the update stops with an error: $output"
[ ! -e "$menu/marker" ] || fail "the update does not replace the old files"
grep -qx 'dockernet=mynet' "$menu/.profile" || fail "the update loses the network name"
grep -q "Enter the name" <<<"$output" && fail "the update asks for a network name that is already saved"
[ -x "$menu/ibramenu.sh" ] || fail "the new menu cannot be started"
[ ! -e "$menu.new" ] && [ ! -e "$menu.old" ] || fail "the update leaves folders behind"

# 5. No usable name saved (version 2.4 saved a blank one): ask, and Enter means ibranet.
for saved in '' 'bad name/x'; do
    echo "dockernet=$saved" >"$menu/.profile"
    output="$(echo | update "$work/new")" || fail "the update stops with an error: $output"
    grep -qx 'dockernet=ibranet' "$menu/.profile" || fail "with the saved name '$saved', Enter does not give ibranet"
done
echo "dockernet=" >"$menu/.profile"
echo "homenet" | update "$work/new" >/dev/null
grep -qx 'dockernet=homenet' "$menu/.profile" || fail "a typed network name is not saved"

# 6. The installer, run again over an installed menu, behaves the same way.
sed -i 's/^dockernet=.*/dockernet=mynet/' "$menu/.profile"
echo "kept" >"$menu/marker"
install() {
    env PATH="$work/bin:$PATH" IBRAMENU_PREFIX="$work/opt/ibracorp" IBRAMENU_CLONE_SOURCE="$1" \
        IBRAMENU_SKIP_PACKAGES=1 IBRAMENU_SKIP_ALIASES=1 IBRAMENU_SKIP_MOTD=1 \
        IBRAMENU_LAUNCHER_DIR="$work/launchers" bash "$repo_root/ibrainstall.sh" </dev/null 2>&1
}
install "$work/not-there" >/dev/null && fail "the installer reports a failed download as a success"
[ -f "$menu/marker" ] || fail "the installer removes the menu when its download fails"
install "$work/new" >/dev/null || fail "the installer stops with an error"
[ ! -e "$menu/marker" ] && [ -x "$menu/ibramenu.sh" ] || fail "the installer does not replace the old files"
grep -qx 'dockernet=mynet' "$menu/.profile" || fail "the installer loses the network name"
[ -x "$work/launchers/ibraupdate" ] || fail "the installer does not create the commands"

[ "$failed" -eq 0 ] && echo "ok    a failed download leaves the menu in place, and updates keep the network"
exit "$failed"
