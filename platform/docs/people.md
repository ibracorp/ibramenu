# People and roles

The person who sets IBRAMENU up is its first **administrator**. On the **Account** page, under
**People**, an administrator gives everyone else an account of their own, so that nobody shares a
password and the **Activity** page shows who did what. Each account has one of three roles:

| Role | What it may do |
|---|---|
| **Viewer** | See everything: servers, guests, containers, apps, logs, reports, alerts and the Activity page. Change nothing, apart from their own password and two-factor codes. |
| **Operator** | Everything a viewer can, and run what is already connected: start, stop and restart guests, containers, Compose projects and services; take snapshots and backups; install updates and run or stop a patch run; update an app (keeping its settings) and undo an update; run a scheduled check or workflow now. |
| **Administrator** | Everything. Only an administrator can roll back to or delete a snapshot, restore a backup, create guests, install, change, take over or remove apps, delete restore points, connect or remove servers and their tokens, update agents, add or change schedules, patch windows, workflows and alerts, back up or restore IBRAMENU, and manage people. |

In short: a viewer looks, an operator keeps things running and up to date, and an administrator
decides what exists and who has access.

- To **add a person**, choose a name, a role and a first password of at least 12 characters, and
  pass the password on in person or over a channel you trust. They change it on their own
  **Account** page, where they can also turn on two-factor codes.
- **Change role** applies straight away, also in a browser where the person is signed in.
- **Reset password** is for someone who forgot theirs or lost their phone. It sets a new password,
  turns their two-factor codes off and signs them out everywhere.
- **Remove** signs the person out for good. What they did stays in the audit log.
- Each of these asks for your own password again, and for your two-factor code if you use them,
  so neither an open browser nor a stolen password is enough to hand out access. A code works
  once, so wait for the next one before another change. You cannot change your own role or remove your own account, so there is always at least
  one administrator.

The role is checked by the server for every request. The pages leave out the buttons a person may
not use, but that is only for comfort: asking the server directly is refused the same way, and a
refused change is written to the audit log. Past 20 refused requests of one account in ten minutes,
one line says that more follow and the rest is only in the server's log, so that nobody can fill
the audit log and bury other lines in it.

Roles in IBRAMENU are separate from what IBRAMENU itself may do on a server. An operator can only
start a guest if the Proxmox connection has actions turned on, and only restart a service if that
server's agent allows it.

If you updated from a version without roles, every account that existed is an administrator, so
nothing changes for you.

## Your password and two-factor codes

**Change your password** on the **Account** page. It asks for the current password, and signs you
out on every other device.

**Two-factor codes** are optional, and worth turning on now that IBRAMENU can change your servers.
On the **Account** page, enter your password, scan the QR code with an authenticator app (Aegis,
2FAS, Google Authenticator, or the one in your password manager) and enter the code it shows. From
then on, signing in needs your password and a code.

- You get **ten recovery codes**, shown once. Each signs you in one time without your phone. Keep
  them away from your password, for example on paper.
- Making new recovery codes and turning two-factor codes off ask for your password and a code. A
  recovery code counts, so you can turn them off after losing the phone.
- Codes depend on the time. If right codes are refused, check the clock of the server.
- Rolling back or deleting a snapshot still asks for the password only.

**Forgot your password, or lost your phone and the recovery codes?** An administrator can reset
it on the **Account** page, under **People**. If you are the only administrator, the command below
shows a new password, turns two-factor codes off and signs you out everywhere. It needs access to
the server, and whoever has that can read IBRAMENU's data anyway. Without a name it resets the
first administrator; `reset-password NAME` resets that account instead:

```bash
# Docker
docker compose exec ibramenu /ibramenu reset-password

# Without Docker. Run it as the ibramenu user, not as root, so the files keep their owner.
sudo -u ibramenu IBRAMENU_DATA_DIR=/var/lib/ibramenu ibramenu reset-password
```
