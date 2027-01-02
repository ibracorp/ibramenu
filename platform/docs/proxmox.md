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
| Download container templates (under Create guests) | The same account, with `Datastore.AllocateTemplate` added to its role | Download templates from the Create page. The privilege also allows adding and removing templates and ISO images on that storage. See [Download a container template](create.md#download-a-container-template). |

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

## Tags and the link to Proxmox

The tags you give a guest in Proxmox are shown after its name. Press a tag, or pick one from
"Any tag" above the table, to see only the guests that have it. Press the tag again to see all
guests. The search box finds tags too. Tags are set in Proxmox: IBRAMENU only reads them, and it
shows them without the colours they have there.

A guest's ID and a node's name are links, marked with an arrow. They open that guest or node in
the Proxmox web interface in a new tab, at the address you connected the server with. Sign in to
Proxmox first if the link shows its sign-in page. The demo has no links, because there's no
Proxmox behind it.

## Resize a guest

"Resize" on a guest changes its CPU cores and memory, and grows its disk. It is there for an
admin once "Create guests" is turned on for the server, because it uses that token: the
`IbramenuCreate` role already holds the privileges it needs (`VM.Config.CPU`, `VM.Config.Memory`,
`VM.Config.Disk` and `Datastore.AllocateSpace`). See [Create guests](create.md).

- **A container** gets its new processor and memory straight away, without a restart.
- **A running virtual machine** keeps what it has until it's next restarted from IBRAMENU or
  from Proxmox. A reboot from inside the virtual machine isn't enough. Until then the panel shows
  what is waiting, such as "After the next restart: 8192 MB memory".
- **A stopped virtual machine** starts with the new values.
- **The disk** is the one the guest starts from: the boot disk of a virtual machine, the root
  disk of a container. It grows straight away, also while the guest runs.

A disk can only grow. Proxmox can't make one smaller again, so growing can't be undone, and
IBRAMENU asks you to type the guest's name and your password first. A container's file system
grows with its disk. Inside a virtual machine the partition and file system have to grow too:
most cloud images do that at the next boot, otherwise do it inside the virtual machine.

IBRAMENU doesn't let you give a guest more cores or memory than its node has. A virtual machine
with more than one CPU socket keeps its processor: change that one in Proxmox. Every resize is
in "Latest actions" and in the audit log, with the old and new disk size.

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
  the power cord, so try Shut down first. The guest's own row says how it is going and how it
  ended, under the buttons, and a failure is shown there with its reason.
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
- **The guest that IBRAMENU itself runs in** is marked "IBRAMENU runs here", which is the case
  after the [one-command install on a node](install.md#on-proxmox-with-one-command). Shut down, Stop and Restart warn that
  IBRAMENU goes offline with it, and that only Proxmox can start it again. Rolling it back and
  backing it up with the guest stopped are refused, because IBRAMENU would stop halfway, and a
  rollback would also undo what IBRAMENU saved since the snapshot. Do those in Proxmox itself. A
  backup in snapshot mode works as usual.
- IBRAMENU recognises its own guest by the network card's address. It can't tell when it runs in
  Docker with a network of its own inside a guest whose agent isn't added under Linux servers.
  Then no guest is marked and nothing is refused: do not shut that guest down unless you can
  start it again from Proxmox.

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
