#!/bin/bash
# Installs IBRAMENU on THIS machine the way a person without Docker does:
# the real packaging/install.sh, the real systemd, and packages that are
# built here and served from this machine instead of GitHub. It installs,
# updates, checks that a damaged download is refused, and removes it again.
#
# Only for a throwaway machine, such as GitHub's. It refuses to start unless
# IBRAMENU_THROWAWAY_MACHINE=yes is set, and unless ports 8090 and 8443 are
# free and no IBRAMENU is installed. Needs sudo, curl, python3, Go and Node.js.
set -u
cd "$(dirname "${BASH_SOURCE[0]}")"
[ "${IBRAMENU_THROWAWAY_MACHINE:-}" = yes ] || { echo "This changes the machine it runs on. Set IBRAMENU_THROWAWAY_MACHINE=yes on a throwaway machine."; exit 1; }
[ -d /run/systemd/system ] || { echo "this machine does not use systemd"; exit 1; }
[ ! -e /usr/local/bin/ibramenu ] && [ ! -e /var/lib/ibramenu ] || { echo "an IBRAMENU is installed on this machine, and this test would remove it"; exit 1; }
export NO_PROXY=127.0.0.1 no_proxy=127.0.0.1

work="$(mktemp -d)"
served_pid=""
checks=0
fails=0
installed=/usr/local/lib/ibramenu/install.sh
cleanup() {
    [ -z "$served_pid" ] || kill "$served_pid" 2>/dev/null
    sudo sh packaging/install.sh --uninstall --delete-data >/dev/null 2>&1
    rm -rf "$work"
}
trap cleanup EXIT

pass() { checks=$((checks + 1)); echo "  ok    $1"; }
fail() { checks=$((checks + 1)); fails=$((fails + 1)); echo "  FAIL  $1"; [ -z "${2:-}" ] || echo "        $2"; }
check() { local what=$1; shift; if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi; }
refuse() { local what=$1; shift; if "$@" >/dev/null 2>&1; then fail "$what"; else pass "$what"; fi; }

old=3.0.0-preview.998
new=3.0.0-preview.999
echo "Building the packages of two versions..."
for version in $old $new; do
    release/build-programs.sh "$version" "$work/served/v$version" >"$work/build.log" 2>&1 || { cat "$work/build.log"; echo "the packages do not build"; exit 1; }
done
# What GitHub's list of releases looks like, newest first, with IBRAMENU 2 in between.
cat >"$work/served/releases" <<END
[
  {"tag_name": "v$new", "prerelease": true, "body": "notes, with \"tag_name\": \"v9.9.9\" in the text"},
  {"tag_name": "v2.5.0", "prerelease": false},
  {"tag_name": "v$old", "prerelease": true}
]
END
(cd "$work/served" && exec python3 -m http.server 18091 --bind 127.0.0.1 >/dev/null 2>&1) &
served_pid=$!
for _ in $(seq 50); do curl -sf http://127.0.0.1:18091/releases >/dev/null && break; sleep 0.1; done
# The installer, pointed at this machine instead of GitHub.
installer() { local script=$1; shift; sudo env IBRAMENU_RELEASES_API=http://127.0.0.1:18091/releases IBRAMENU_DOWNLOADS=http://127.0.0.1:18091 NO_PROXY=127.0.0.1 no_proxy=127.0.0.1 sh "$script" "$@"; }
web=https://127.0.0.1:8090
api() { curl -sk -b "$work/cookies" -c "$work/cookies" -X "$1" -H 'Content-Type: application/json' ${3:+-d "$3"} "$web/api/v1/$2"; }

echo "Install"
refuse "it refuses to run without root" sh packaging/install.sh
installer packaging/install.sh --version "$old" >"$work/out" 2>&1 || { cat "$work/out"; sudo journalctl -u ibramenu -n 30 --no-pager; fail "the installer failed"; exit 1; }
check "the service runs" systemctl is-active --quiet ibramenu
check "the service starts with the machine" systemctl is-enabled --quiet ibramenu
[ "$(/usr/local/bin/ibramenu version)" = "$old" ] && pass "the version that was asked for is installed" || fail "the version that was asked for is installed"
[ "$(ps -o user= -p "$(systemctl show ibramenu --property=MainPID --value)")" = ibramenu ] && pass "it runs as its own user" || fail "it runs as its own user"
[ "$(sudo stat -c '%a %U' /var/lib/ibramenu)" = "700 ibramenu" ] && pass "only that user can open the data folder" || fail "only that user can open the data folder" "$(sudo stat -c '%a %U' /var/lib/ibramenu)"
check "the web interface answers over HTTPS" curl -skf "$web/api/v1/health"
check "the agents for Linux servers are in place" test -x /usr/local/lib/ibramenu/agents/ibramenu-agent-linux-amd64 -a -x /usr/local/lib/ibramenu/agents/ibramenu-agent-linux-arm64
code="$(sed -n 's/^    \([A-Za-z0-9-]\{4,\}\)$/\1/p' "$work/out")"
[ -n "$code" ] && pass "the installer shows the setup code" || fail "the installer shows the setup code" "$(cat "$work/out")"
api POST setup "{\"code\":\"$code\",\"name\":\"ada\",\"password\":\"correct horse battery\"}" | grep -q signed-in && pass "the setup code it shows is the right one" || fail "the setup code it shows is the right one"

echo "Update"
installer "$installed" >"$work/out" 2>&1 || { cat "$work/out"; fail "the update failed"; }
grep -q "Updating IBRAMENU from $old to $new" "$work/out" && pass "the installed script finds the newest release, past IBRAMENU 2 and the text of release notes" || fail "the installed script finds the newest release" "$(cat "$work/out")"
[ "$(/usr/local/bin/ibramenu version)" = "$new" ] && pass "the new version is installed" || fail "the new version is installed"
check "the service runs again" systemctl is-active --quiet ibramenu
api GET session | grep -q '"state":"signed-in"' && pass "the account and the sign-in are kept" || fail "the account and the sign-in are kept" "$(api GET session)"
grep -q "setup code" "$work/out" && fail "an update shows no setup code" || pass "an update shows no setup code"
installer "$installed" >"$work/out" 2>&1
grep -q "Nothing to do" "$work/out" && pass "running it again changes nothing" || fail "running it again changes nothing" "$(cat "$work/out")"

echo "A download that is not what was published"
sed -i "s/^[0-9a-f]\{64\}/$(printf '0%.0s' $(seq 64))/" "$work/served/v$old/SHA256SUMS"
before="$(sha256sum /usr/local/bin/ibramenu)"
if installer "$installed" --version "$old" >"$work/out" 2>&1; then fail "a package that doesn't match its checksum is refused"; else pass "a package that doesn't match its checksum is refused"; fi
grep -q "doesn't match its checksum" "$work/out" && pass "and the installer says why" || fail "and the installer says why" "$(cat "$work/out")"
[ "$(sha256sum /usr/local/bin/ibramenu)" = "$before" ] && systemctl is-active --quiet ibramenu && pass "and the installed program keeps running" || fail "and the installed program keeps running"
if installer "$installed" --version 3.0.0-preview.997 >"$work/out" 2>&1; then fail "a version that was never published is refused"; else pass "a version that was never published is refused"; fi

echo "Your own settings"
sudo mkdir -p /etc/systemd/system/ibramenu.service.d
printf '[Service]\nEnvironment=IBRAMENU_LISTEN=127.0.0.1:8091\n' | sudo tee /etc/systemd/system/ibramenu.service.d/override.conf >/dev/null
installer packaging/install.sh --from . >"$work/out" 2>&1 || { cat "$work/out"; fail "installing from the folder of the code failed"; }
[ "$(/usr/local/bin/ibramenu version)" = "$(./bin/ibramenu version)" ] && pass "a build of the code installs with --from" || fail "a build of the code installs with --from"
check "a setting made with systemctl edit survives an update" curl -skf https://127.0.0.1:8091/api/v1/health
sudo rm -rf /etc/systemd/system/ibramenu.service.d

echo "Remove"
installer "$installed" --uninstall >"$work/out" 2>&1
refuse "the service is gone" systemctl is-active --quiet ibramenu
check "the program is gone" test ! -e /usr/local/bin/ibramenu -a ! -e /usr/local/lib/ibramenu -a ! -e /etc/systemd/system/ibramenu.service
check "the data is kept" sudo test -e /var/lib/ibramenu/ibramenu.db
installer packaging/install.sh --version "$new" >"$work/out" 2>&1
grep -q "sign in as before" "$work/out" && pass "installing again finds the data" || fail "installing again finds the data" "$(cat "$work/out")"
api GET session | grep -q '"state":"signed-in"' && pass "and the account is still there" || fail "and the account is still there"
installer "$installed" --uninstall --delete-data >"$work/out" 2>&1
check "removing with the data leaves nothing" sudo test ! -e /var/lib/ibramenu -a ! -e /usr/local/bin/ibramenu
refuse "and the user is gone" id ibramenu

echo
echo "$checks checks, $fails failed"
[ "$fails" -eq 0 ]
