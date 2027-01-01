# Proxmox servers and guests

Connecting a server is part of [First setup](first-setup.md). This page covers what the setup command does on your server, and what you can do with guests once it is connected.

## What the setup command does

The command is plain shell that you can read on the page before you run it. It sends nothing over
the network, and it only uses Proxmox's own `pveum`.

| You tick | Account in Proxmox | What it can do |
| --- | --- | --- |
| See everything (always) | `ibramenu@pve` with the role `PVEAuditor` on `/` | Read. It cannot change anything. |
| Control guests | `ibramenu-actions@pve` with the role `IbramenuPower` on `/vms` and `/storage` | Start and stop guests, snapshots, backups. |
| Create guests | `ibramenu-create@pve` with the role `IbramenuCreate` on `/vms`, `/storage` and `/sdn/zones` | Make new guests, and restore a backup as a new guest. Proxmox's right to create also allows deleting. |

Each account gets its own API token, named `setup`, and IBRAMENU uses each token only for its own
part. Looking at a server never uses a token that can change it.

- **Only some guests or storages.** Open "Limit this to certain guests or storage" before you show
  the command. Control is then given on paths such as `/vms/105`, and storage on paths such as
  `/storage/backups`. Creating always covers `/vms`, because a new guest gets a new number.
- **Adding or changing something later.** Press "Change permissions" on a connected server, tick
  what you want, run the new command and paste its code. You can also run it to replace the tokens.
- **Accounts that you made by hand.** The command reuses users and roles that exist and brings the
  roles up to date. Tokens that you made yourself are not touched, so a connection that uses them
  keeps working until you paste the new code. Afterwards you can delete the old tokens in Proxmox.
- **Running it again** replaces the `setup` tokens, so the code from the earlier run stops working.
  Paste the new one.
- The setup code holds the new tokens. Treat it like a password. IBRAMENU saves the tokens
  encrypted and never shows them again.
- If the address you enter shows another certificate than the node where you ran the command (in a
  cluster, or behind a proxy), IBRAMENU asks you to compare the fingerprint with the one Proxmox
  shows for `pve-ssl.pem` under your node, System, Certificates.

You can still make every token by hand: press "Enter a token manually instead". The sections below
show the commands for that.

## Start, stop, snapshot and back up guests

After connecting, IBRAMENU can only read a server. To let it start, shut down, restart and stop
virtual machines and containers, work with their snapshots and back them up, press "Turn on actions" on the server
and enter a second API token. The setup command above does this for you. By hand, these commands create a token that can do nothing else:

```bash
pveum role add IbramenuPower --privs "VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace"
pveum user add ibramenu-actions@pve
pveum acl modify /vms --users ibramenu-actions@pve --roles IbramenuPower
pveum acl modify /storage --users ibramenu-actions@pve --roles IbramenuPower
pveum user token add ibramenu-actions@pve actions --privsep 0
```

To let IBRAMENU control only some guests, give the role on a path such as `/vms/105` for each of
them, in place of `/vms`. Leave a right out of the role, and IBRAMENU cannot do that part: without
`VM.Snapshot.Rollback`, for example, it can take snapshots but never roll back. The line with
`/storage` is only for backups: it lets the token use space on your storage. To allow only one
storage, use a path such as `/storage/backups`.

If you made the role for an earlier version, add the new rights. The token stays as it is.

```bash
pveum role modify IbramenuPower --privs "VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace"
pveum acl modify /storage --users ibramenu-actions@pve --roles IbramenuPower
```

- **Start** happens at once. **Shut down**, **Restart** and **Stop** ask first. Stop is like pulling
  the power cord, so try Shut down first.
- **Snapshots** on a guest lists its snapshots and takes a new one. The memory of a running virtual
  machine is not included, so a snapshot is like the state after a power cut at that moment.
  If Proxmox can't take snapshots of a guest (its disk is on storage without snapshot support, or a
  container has a bind mount), the panel says so, with what to do about it.
- **Roll back** throws away everything that changed in the guest since the snapshot, and **Delete**
  removes a snapshot for good. Neither can be undone, so both ask you to type the name of the guest
  and your password.
- **Backups** on a guest lists its backups, newest first, and makes one now on a storage that allows
  backups. You choose whether the guest keeps running or is stopped meanwhile. IBRAMENU never removes
  older backups to make room, whatever the storage is set to keep, so watch the space on the storage.
  Proxmox only shows a backup to an account with `VM.Backup` on the guest and
  `Datastore.AllocateSpace` on the storage that holds it, and leaves it out of the list otherwise,
  without an error. The read-only account has neither, so IBRAMENU also reads the list with the
  tokens for control and for creating. If the panel sees no backups that Proxmox shows, give one
  of those accounts its role on the storage with the backups.
- **Restore** on a backup brings it back as a new guest with an ID of its own, on the same node.
  The guest that was backed up is not changed and nothing is overwritten, so you can look inside
  the copy, or take over from a broken guest once you are sure. You choose the ID and the storage
  for its disks. The new guest stays off until you start it. It has the name and settings from the
  backup, with new MAC addresses: if it uses a static IP address, change it on one of the two
  before you run both. Restoring creates a guest, so it needs "Create guests" to be turned on for
  the server. IBRAMENU does not restore over a guest that exists; do that in Proxmox itself.
- The **Activity** page lists every action on every server, and the audit log: who did what, to
  which system, and the result, including what was refused. Under "Linux servers and Docker" it
  lists every change on a Linux server: updates, services, the agent, and Docker containers.
  Finished actions and runs are kept for 90 days and the audit log for a year, then cleared. The
  [settings](settings.md) change how long, or keep everything.
- "Latest actions" shows who did what and how it ended. If IBRAMENU restarts while Proxmox is still
  working, the action carries on in Proxmox and IBRAMENU picks it up again.
- "Turn off actions" makes IBRAMENU forget the second token. Then delete the token in Proxmox too.
- Do not shut down the guest that IBRAMENU itself runs in, unless you can start it again from Proxmox.

## Pending updates of Proxmox itself

**Home** shows how many updates are pending on the nodes of each Proxmox server, in the column
**Pending updates** under "Proxmox and backups", and a
[scheduled check](maintenance.md#scheduled-checks) of Proxmox lists them for each node. These are
the updates of Proxmox VE and of the Debian system under it, the same list as the node's
**Updates** page in Proxmox.

IBRAMENU only shows them. To install them, open the node in Proxmox, go to **Updates** and choose
**Upgrade**, or run `apt update && apt full-upgrade` in the node's shell.

- **The list is as fresh as the node's own.** Proxmox refreshes its package lists once a day.
  IBRAMENU doesn't refresh them, because that takes a privilege that can also change the node.
- **Security updates aren't marked.** Proxmox doesn't say which updates are security updates, so
  pending updates on a node are shown as worth knowing, not as needing attention.
- **A node that is offline isn't asked.** It is already listed as offline.

### "Can't see pending updates"

IBRAMENU reads the list with its read-only token. Proxmox VE 9.2.31 and later show the list to
such a token. Older versions only show it to an account with the privilege `Sys.Modify`, which
also lets that account change the node's network, time, repositories and other settings.
IBRAMENU doesn't ask for that privilege. Instead, Home and the report say **Can't see pending
updates on node ...**, which is not the same as no updates.

To fix it, update Proxmox on that node once. From 9.2.31 on, the updates show by themselves, and
nothing has to change in IBRAMENU or in the token.

If a node on 9.2.31 or later still says this, the read-only token lacks Proxmox's read-only role.
Run the setup command again from **Change permissions** on the Proxmox page, or give it the role
in the node's shell:

```
pveum acl modify / --users ibramenu@pve --roles PVEAuditor
```
