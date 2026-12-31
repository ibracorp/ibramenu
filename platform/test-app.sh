#!/bin/bash
# Starts the finished program in an empty folder and checks it from the outside:
# the web interface, setup, sign-in, private data, two-factor codes, a new password, a second start,
# an action on a fake Proxmox server that is under way while the program restarts,
# a scheduled check, an alert about it that arrives by email, a backup of IBRAMENU itself that is restored, and a scheduled backup.
# Build it first with: make build
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
# A test asks nobody outside this machine for anything.
export IBRAMENU_UPDATE_CHECK=off

work="$(mktemp -d)"
pid=""
fake_pid=""
mail_pid=""
trap 'kill $pid $fake_pid $mail_pid 2>/dev/null || true; rm -rf "$work"' EXIT
address="127.0.0.1:18090"

start() {
    IBRAMENU_LISTEN="$address" IBRAMENU_DATA_DIR="$work/data" ./bin/ibramenu 2>"$work/log" &
    pid=$!
    for _ in $(seq 50); do
        curl -sf --noproxy 127.0.0.1 "http://$address/api/v1/health" >"$work/health" && return
        sleep 0.1
    done
    echo "FAIL  the program does not answer"
    cat "$work/log"
    exit 1
}
stop() {
    kill -TERM "$pid"
    wait "$pid" || { echo "FAIL  the program did not stop cleanly"; cat "$work/log"; exit 1; }
    pid=""
}
get() { curl -sf --noproxy 127.0.0.1 "http://$address$1"; }
get_any() { curl -s --noproxy 127.0.0.1 "http://$address$1" "${@:2}"; } # also prints the answer to a refused request
# post PATH JSON: sends the JSON, keeps the cookie and prints the answer.
post() {
    curl -s --noproxy 127.0.0.1 -c "$work/cookies" -H 'Content-Type: application/json' \
        -d "$2" "http://$address/api/v1/$1"
}
session() { curl -s --noproxy 127.0.0.1 -b "$work/cookies" "http://$address/api/v1/session"; }
expect() { # expect WHAT TEXT ANSWER
    grep -qF "$2" <<<"$3" || { echo "FAIL  $1: $3"; exit 1; }
}

start
grep -q '"status":"ok"' "$work/health"
page="$(get /)"
script="$(grep -oE '/assets/[^"]+\.js' <<<"$page" | head -1)"
[ -n "$script" ] || { echo "FAIL  the web interface is not in the program"; exit 1; }
get "$script" >/dev/null || { echo "FAIL  the page's script is missing"; exit 1; }
[ "$(stat -c %a "$work/data")" = 700 ] || { echo "FAIL  other users can open the data folder"; exit 1; }

code="$(sed -n 's/.*"setup code"=//p' "$work/log")"
[ -n "$code" ] || { echo "FAIL  the log has no setup code"; cat "$work/log"; exit 1; }
password="correct horse battery"
expect "wrong setup code" '"error"' "$(post setup "{\"code\":\"wrong\",\"name\":\"ada\",\"password\":\"$password\"}")"
expect "setup" '"signed-in"' "$(post setup "{\"code\":\"$code\",\"name\":\"ada\",\"password\":\"$password\"}")"
[ "$(stat -c %a "$work/data/secret.key")" = 600 ] || { echo "FAIL  other users can read the key file"; exit 1; }
expect "Proxmox servers, signed out" 'Sign in first' "$(get_any /api/v1/proxmox)"
expect "Proxmox servers" '{"connections":[]}' "$(get_any /api/v1/proxmox -b "$work/cookies")"
expect "the home page, signed out" 'Sign in first' "$(get_any /api/v1/overview)"
expect "the home page with nothing connected" '"linux":[],"proxmox":[]' "$(get_any /api/v1/overview -b "$work/cookies")"
# Every copy of IBRAMENU carries its licence and the licences of what it is built with.
expect "the licence, signed out" 'GNU GENERAL PUBLIC LICENSE' "$(get_any /license.txt)"
expect "the licences of its parts, signed out" 'modernc.org/sqlite' "$(get_any /third-party-licenses.txt)"
expect "the licences from the command" 'The licences of what IBRAMENU is built with' "$(./bin/ibramenu licences)"
expect "the agent's licences from the command" 'go.yaml.in/yaml/v3' "$(./bin/agents/ibramenu-agent-linux-$(go env GOARCH) licences)"
IBRAMENU_LISTEN="$address" ./bin/ibramenu healthcheck || { echo "FAIL  healthcheck fails while the program runs"; exit 1; }
echo "memory in use: $(($(awk '/VmRSS/ {print $2}' "/proc/$pid/status") / 1024)) MB, program size: $(du -m bin/ibramenu | cut -f1) MB"

# Two-factor codes: the secret from the setup makes the codes, as an authenticator app does.
app_code() { # app_code SECRET STEPS_FROM_NOW
    python3 -c 'import base64, hashlib, hmac, struct, sys, time
key = base64.b32decode(sys.argv[1] + "=" * (-len(sys.argv[1]) % 8))
sum = hmac.new(key, struct.pack(">Q", int(time.time()) // 30 + int(sys.argv[2])), hashlib.sha1).digest()
at = sum[-1] & 15
print("%06d" % ((struct.unpack(">I", sum[at:at + 4])[0] & 0x7FFFFFFF) % 1000000))' "$1" "$2"
}
account() { # account PATH JSON: a request of the signed-in person
    curl -s --noproxy 127.0.0.1 -b "$work/cookies" -H 'Content-Type: application/json' -d "$2" "http://$address/api/v1/account/$1"
}
secret="$(account two-factor/setup "{\"password\":\"$password\"}" | sed -n 's/.*"secret":"\([A-Z2-7]*\)".*/\1/p')"
[ -n "$secret" ] || { echo "FAIL  the setup of two-factor codes gave no secret"; exit 1; }
expect "turn on two-factor codes" '"recoveryCodes"' "$(account two-factor "{\"code\":\"$(app_code "$secret" 0)\"}")"
expect "sign-in without a code" '"code-needed"' "$(post session "{\"name\":\"ada\",\"password\":\"$password\"}")"
expect "sign-in with a wrong code" '"error"' "$(post session "{\"name\":\"ada\",\"password\":\"$password\",\"code\":\"AAAA-AAAA-AAAA\"}")"
stop
! IBRAMENU_LISTEN="$address" ./bin/ibramenu healthcheck 2>/dev/null || { echo "FAIL  healthcheck passes while the program is stopped"; exit 1; }

start
! grep -q "setup code" "$work/log" || { echo "FAIL  there is a setup code after setup"; exit 1; }
# The secret is still readable after a restart. The code of the setup is used up, so this is the next one.
expect "sign-in with a code after a restart" '"signed-in"' \
    "$(post session "{\"name\":\"ada\",\"password\":\"$password\",\"code\":\"$(app_code "$secret" 1)\"}")"
expect "session after a restart" '"signed-in"' "$(session)"
reset="$(IBRAMENU_DATA_DIR="$work/data" ./bin/ibramenu reset-password)"
new_password="$(sed -n 's/^New password: //p' <<<"$reset")"
expect "the reset says that two-factor codes are off" 'Two-factor codes are now off' "$reset"
expect "session after a new password" '"signed-out"' "$(session)"
expect "old password" '"error"' "$(post session "{\"name\":\"ada\",\"password\":\"$password\"}")"
expect "new password" '"signed-in"' "$(post session "{\"name\":\"ada\",\"password\":\"$new_password\"}")"

# Roles: a viewer reads and changes nothing, and reset-password takes a name.
as() { # as JAR METHOD PATH [JSON]: asks with that person's cookies and prints the answer
    curl -s --noproxy 127.0.0.1 -b "$work/$1" -c "$work/$1" -X "$2" ${4:+-H 'Content-Type: application/json' -d "$4"} "http://$address/api/v1/$3"
}
expect "the first account is an administrator" '"role":"admin"' "$(session)"
expect "add a viewer" '"role":"viewer"' \
    "$(as cookies POST people "{\"name\":\"vik\",\"role\":\"viewer\",\"newPassword\":\"a password for vik\",\"password\":\"$new_password\"}")"
expect "the viewer signs in" '"role":"viewer"' "$(as viewer POST session '{"name":"vik","password":"a password for vik"}')"
expect "the viewer reads" '"connections"' "$(as viewer GET proxmox)"
expect "the viewer changes nothing" "Your account is a viewer" "$(as viewer POST hosts/codes '{}')"
expect "the viewer sees no accounts" "Your account is a viewer" "$(as viewer GET people)"
expect "the viewer cannot make themselves an administrator" "Your account is a viewer" \
    "$(as viewer PUT people/2/role '{"role":"admin","password":"a password for vik"}')"
viewer_password="$(IBRAMENU_DATA_DIR="$work/data" ./bin/ibramenu reset-password vik | sed -n 's/^New password: //p')"
expect "the viewer's session after a reset by name" '"signed-out"' "$(as viewer GET session)"
expect "the viewer's new password" '"role":"viewer"' "$(as viewer POST session "{\"name\":\"vik\",\"password\":\"$viewer_password\"}")"
expect "the administrator is not reset with them" '"signed-in"' "$(session)"
expect "remove the viewer" '{}' "$(as cookies POST people/2/remove "{\"password\":\"$new_password\"}")"
expect "the removed viewer's session" '"signed-out"' "$(as viewer GET session)"
! grep -qF -e "$password" -e "$new_password" -e "$secret" -e "$viewer_password" -e "a password for vik" "$work/log" || { echo "FAIL  the log has a password or the two-factor secret"; exit 1; }

# A fake Proxmox server, whose tasks take two seconds.
go build -o "$work/fakeproxmox" ./internal/proxmox/proxmoxtest/fakeproxmox
"$work/fakeproxmox" -task-time 2s >"$work/fake" &
fake_pid=$!
for _ in $(seq 50); do grep -q '^action_secret=' "$work/fake" && break; sleep 0.1; done
fake() { sed -n "s/^$1=//p" "$work/fake"; }
send() { # send METHOD PATH JSON
    curl -s --noproxy 127.0.0.1 -b "$work/cookies" -X "$1" -H 'Content-Type: application/json' -d "$3" "http://$address/api/v1/$2"
}
expect "connect Proxmox" '"connected"' "$(send POST proxmox \
    "{\"address\":\"$(fake address)\",\"tokenId\":\"$(fake token_id)\",\"secret\":\"$(fake secret)\",\"fingerprint\":\"$(fake fingerprint)\"}")"
expect "action without an action token" 'Actions are turned off' "$(send POST proxmox/1/guests/101/actions '{"action":"start"}')"
expect "turn on actions" '"saved"' "$(send PUT proxmox/1/action-token \
    "{\"tokenId\":\"$(fake action_token_id)\",\"secret\":\"$(fake action_secret)\"}")"
expect "start a guest" '"state":"running"' "$(send POST proxmox/1/guests/101/actions '{"action":"start"}')"
stop # in the middle of the job
start
for _ in $(seq 100); do
    jobs="$(get_any /api/v1/proxmox/1/jobs -b "$work/cookies")"
    grep -q '"state":"ok"' <<<"$jobs" && break
    sleep 0.1
done
expect "the job after a restart" '"guestName":"windows-test","guestKind":"vm","state":"ok"' "$jobs"
expect "the guest after the job" '"name":"windows-test","kind":"vm","node":"pve1","status":"running"' "$(get_any /api/v1/proxmox/1/inventory -b "$work/cookies")"

# Snapshots: taking one needs no password, rolling back does.
wait_for_job() { # wait_for_job TEXT: until the latest job has TEXT
    for _ in $(seq 100); do
        jobs="$(get_any /api/v1/proxmox/1/jobs -b "$work/cookies")"
        grep -q "^{\"jobs\":\[{[^}]*$1" <<<"$jobs" && return
        sleep 0.1
    done
    echo "FAIL  no job with $1: $jobs"
    exit 1
}
expect "take a snapshot" '"subject":"before-test"' "$(send POST proxmox/1/guests/101/actions '{"action":"snapshot","snapshot":"before-test"}')"
wait_for_job '"action":"snapshot","subject":"before-test"[^}]*"state":"ok"'
expect "the new snapshot" '"name":"before-test"' "$(get_any /api/v1/proxmox/1/guests/101/snapshots -b "$work/cookies")"
rollback='{"action":"rollback","snapshot":"before-test","confirm":"windows-test","password":'
expect "roll back with a wrong password" 'Incorrect password' "$(send POST proxmox/1/guests/101/actions "$rollback\"wrong\"}")"
expect "roll back" '"action":"rollback"' "$(send POST proxmox/1/guests/101/actions "$rollback\"$new_password\"}")"
wait_for_job '"action":"rollback","subject":"before-test"[^}]*"state":"ok"'

# A backup, which shows up in the list of the guest's backups when it is done.
expect "no backup yet" '{"backups":[]}' "$(get_any /api/v1/proxmox/1/guests/101/backups -b "$work/cookies")"
expect "back up" '"action":"backup","subject":"backups"' "$(send POST proxmox/1/guests/101/actions '{"action":"backup","storage":"backups","mode":"snapshot"}')"
wait_for_job '"action":"backup","subject":"backups"[^}]*"state":"ok"'
expect "the new backup" '"storage":"backups"' "$(get_any /api/v1/proxmox/1/guests/101/backups -b "$work/cookies")"

# A scheduled check of Proxmox: saved, run now, and still there after a restart.
# The program has the time zones in it, so it needs none from this computer.
check='{"name":"Nightly","kind":"check","enabled":true,"days":[0,1,2,3,4,5,6],"time":"03:30","zone":"Australia/Sydney","checks":["proxmox"],"allServers":false,"servers":[]}'
expect "a schedule in an unknown time zone" 'valid time zone' "$(TZ=UTC send POST schedules "${check/Australia\/Sydney/Mars\/Olympus}")"
expect "add a schedule" '"nextDue":' "$(send POST schedules "$check")"

# Alerts by email, to a fake mail server. The password of a mail server is never sent unencrypted.
go build -o "$work/fakesmtp" ./internal/alerts/alertstest/fakesmtp
"$work/fakesmtp" >"$work/mail" &
mail_pid=$!
for _ in $(seq 50); do grep -q '^port=' "$work/mail" && break; sleep 0.1; done
mail_port="$(sed -n 's/^port=//p' "$work/mail")"
channel="{\"name\":\"Mail\",\"kind\":\"email\",\"enabled\":true,\"events\":[\"check\"],\"email\":{\"host\":\"127.0.0.1\",\"port\":$mail_port,\"security\":\"none\",\"username\":\"\",\"from\":\"ibramenu@example.com\",\"to\":[\"ada@example.com\"]}}"
expect "alerts, signed out" 'Sign in first' "$(get_any /api/v1/alerts)"
expect "a password without encryption" "won't send a password" "$(send POST alerts/channels "${channel/\"username\":\"\"/\"username\":\"ada\"}")"
expect "a webhook that is not Discord's" "isn't a Discord webhook URL" "$(send POST alerts/channels \
    '{"name":"Chat","kind":"discord","enabled":true,"events":["check"],"webhook":"https://127.0.0.1/api/webhooks/1/abc"}')"
expect "add an alert channel" '"name":"Mail","kind":"email"' "$(send POST alerts/channels "$channel")"
expect "send a test alert" '{}' "$(send POST alerts/channels/1/test '{}')"
for _ in $(seq 50); do grep -q 'Test alert from IBRAMENU' "$work/mail" && break; sleep 0.1; done
expect "the test alert by email" 'Subject: [IBRAMENU] Test alert from IBRAMENU' "$(cat "$work/mail")"
expect "run the check now" '"state":"running"' "$(send POST schedules/1/run '{}')"
for _ in $(seq 100); do
    result="$(get_any /api/v1/schedule-runs/1 -b "$work/cookies")"
    grep -q '"state":"running"' <<<"$result" || break
    sleep 0.1
done
expect "the check's result" '"state":"attention"' "$result"
expect "the check's report" 'No backup job covers' "$result"
# The check found something, so an alert goes out by itself.
for _ in $(seq 150); do grep -q 'Nightly' "$work/mail" && break; sleep 0.1; done
expect "the alert about the check" 'things need attention' "$(cat "$work/mail")"
expect "what the alert lists" 'No backup job covers' "$(cat "$work/mail")"
expect "the alert in the list" '"channel":"Mail","state":"sent"' "$(get_any /api/v1/alerts -b "$work/cookies")"
stop
start
expect "the schedule after a restart" '"name":"Nightly","kind":"check","enabled":true' "$(get_any /api/v1/schedules -b "$work/cookies")"
expect "the result after a restart" '"runs":[{"id":1,' "$(get_any /api/v1/schedules -b "$work/cookies")"
! grep -qF -e "$(fake secret)" -e "$(fake action_secret)" "$work/log" || { echo "FAIL  the log has a token"; exit 1; }
! grep -aqF -e "$(fake secret)" -e "$(fake action_secret)" "$work/data/ibramenu.db"* || { echo "FAIL  the database has a token as text"; exit 1; }

# A backup of IBRAMENU itself: downloaded, then restored after a change. The
# program starts itself again with the restored data, as the same process.
backup_password="a password for the backup"
curl -s --noproxy 127.0.0.1 -b "$work/cookies" -H 'Content-Type: application/json' -o "$work/backup" \
    -d "{\"password\":\"$new_password\",\"passphrase\":\"$backup_password\"}" "http://$address/api/v1/backup"
[ "$(head -c 15 "$work/backup")" = "IBRAMENU-BACKUP" ] || { echo "FAIL  the download is not a backup: $(head -c 200 "$work/backup")"; exit 1; }
! grep -aqF -e "SQLite" -e "$(cat "$work/data/secret.key")" -e "$(fake secret)" "$work/backup" || { echo "FAIL  the backup can be read without its password"; exit 1; }
[ -z "$(ls "$work/data" | grep -v -e '^ibramenu\.db' -e '^secret\.key$' -e '^https$')" ] || { echo "FAIL  the backup left files behind: $(ls "$work/data")"; exit 1; }
expect "remove the schedule" '{}' "$(send DELETE schedules/1 '')"
restore() { # restore BACKUP_PASSWORD
    curl -s --noproxy 127.0.0.1 -b "$work/cookies" --form-string "password=$new_password" --form-string "code=" \
        --form-string "passphrase=$1" -F "file=@$work/backup" "http://$address/api/v1/restore"
}
expect "restore with a wrong backup password" 'Incorrect backup password' "$(restore "another password")"
expect "the schedule is still removed" '"schedules":[]' "$(get_any /api/v1/schedules -b "$work/cookies")"
expect "restore" '"state":"restarting"' "$(restore "$backup_password")"
for _ in $(seq 100); do
    grep -q "the backup is restored" "$work/log" && get /api/v1/health >/dev/null 2>&1 && break
    sleep 0.1
done
grep -q "the backup is restored" "$work/log" || { echo "FAIL  the program did not start again with the backup"; cat "$work/log"; exit 1; }
kill -0 "$pid" || { echo "FAIL  the program is gone after the restore"; cat "$work/log"; exit 1; }
expect "the session from before the restore" '"signed-out"' "$(session)"
expect "sign-in after the restore" '"signed-in"' "$(post session "{\"name\":\"ada\",\"password\":\"$new_password\"}")"
expect "the schedule is back" '"name":"Nightly","kind":"check","enabled":true' "$(get_any /api/v1/schedules -b "$work/cookies")"
expect "Proxmox after the restore" '"name":"windows-test"' "$(get_any /api/v1/proxmox/1/inventory -b "$work/cookies")"
[ -f "$work/data/before-restore/ibramenu.db" ] || { echo "FAIL  the data from before the restore was not kept"; exit 1; }
[ ! -e "$work/data/restore-pending" ] && [ ! -e "$work/data/restored" ] || { echo "FAIL  the restore left files behind"; exit 1; }
! grep -qF -e "$backup_password" -e "$new_password" "$work/log" || { echo "FAIL  the log has a password"; exit 1; }

# Scheduled backups: a plan is saved, a backup is made into the folder and
# can be downloaded, and the saved backup password is not readable.
plan='"enabled":true,"days":[0,1,2,3,4,5,6],"time":"02:30","zone":"Australia/Sydney","keep":2'
expect "a plan needs the password" 'Incorrect password' "$(send PUT backup/schedule "{$plan,\"password\":\"wrong\",\"passphrase\":\"$backup_password\"}")"
expect "save the plan" '"hasPassword":true' "$(send PUT backup/schedule "{$plan,\"password\":\"$new_password\",\"passphrase\":\"$backup_password\"}")"
expect "back up now" '"ok":true' "$(send POST backup/schedule/run '')"
saved="$(ls "$work/data/backups")"
[ "$(wc -l <<<"$saved")" = 1 ] || { echo "FAIL  the backup folder holds: $saved"; exit 1; }
[ "$(get_any "/api/v1/backup/saved/$saved" -b "$work/cookies" | head -c 15)" = "IBRAMENU-BACKUP" ] || { echo "FAIL  the saved backup can't be downloaded"; exit 1; }
! grep -aqF "$backup_password" "$work/data/ibramenu.db" "$work/data/ibramenu.db-wal" "$work/log" 2>/dev/null || { echo "FAIL  the backup password can be read"; exit 1; }
stop
echo "ok    the finished program works"
