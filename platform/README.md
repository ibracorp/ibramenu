# IBRAMENU 3.0

The web platform that will follow the Bash menu: one page for your Proxmox VE servers, Linux
servers, Docker and apps. **This is an early version, for testing.** It has had one full test on
a real server, so use it on things you can afford to lose.

It shows the nodes, virtual machines, containers, storage and backup jobs of your Proxmox VE
servers, and what needs attention. It only reads, until you turn on more. Then it can start, stop,
snapshot, back up and create guests, look after Linux servers through a small agent, manage Docker
on them, install apps from a catalogue, run checks and updates on a schedule, and alert you on
Discord or by email when something needs attention.

To use IBRAMENU today, see the [main page](../README.md). 3.0 is developed on the `v3` branch, so
nothing here can reach 2.x installs.

**Early preview:** there is a ready-made image, so you install and update without building
anything. Read [the preview notes](PREVIEW.md) first: they say what to be careful with, how to
update, and how to report a problem.

## Look around first: the demo

The demo is IBRAMENU with made-up servers: a small Proxmox cluster, three Linux servers, Docker
and a handful of apps. Start a guest, install updates, install an app or take one over from
IBRAMENU 2, and see what happens. Nothing reaches a real machine.

```bash
docker run --rm -p 8090:8090 ghcr.io/ibracorp/ibramenu:preview demo
```

Open `https://<address of the machine>:8090`. The browser warns the first time, as it does for an
installation, because the demo makes its own certificate. The sign-in page gives the name and
password. The image has the demo from the second preview on. From the code it is `make build`, then
`./bin/ibramenu demo`.

A demo is kept apart from a real installation:

- It never opens your data folder. It keeps its own database in a temporary folder and deletes
  it when it stops, so every start is a fresh demo.
- Its servers are stand-ins inside the program. You can't connect a Proxmox server or add a Linux
  server to a demo, and it never signs in to another machine or sends an alert.
- Every page says "Demo" under the top bar.

It listens like an installation does (see [Settings](#settings)), so it can run beside one on
another port: `IBRAMENU_LISTEN=127.0.0.1:8091 ./bin/ibramenu demo`. Everyone who can open it
signs in with the same account, so don't put a demo on the internet as it is.

## Install

IBRAMENU is one small program. It needs about 35 MB of memory, and no database server.

Put it on a machine that can reach your Proxmox servers, such as a small VM or container. It does
not have to run on a Proxmox node, and it is safer not to.

### With Docker

```bash
mkdir ibramenu && cd ibramenu
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3/platform/release/compose.yaml
docker compose up -d
docker compose logs ibramenu    # shows the setup code
```

This runs the newest preview from the image `ghcr.io/ibracorp/ibramenu`, for Intel/AMD and ARM.
The container runs without root, without any extra rights and with a read-only system. Its data is
in the volume `ibramenu-data`. To update, run `docker compose pull` and `docker compose up -d`.

### With Docker, from the code

To try what is newer than the last preview, or your own changes, build the image yourself:

```bash
git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
docker compose up -d --build
docker compose logs ibramenu    # shows the setup code
```

Its data is in the volume `platform_ibramenu-data`. [The preview notes](PREVIEW.md) say how to
move from this to the image and keep that data.

### Without Docker

You need Go 1.27, Node.js 24 and `make` to build it, on any computer. The server itself only needs
the finished program.

```bash
git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
make build

sudo install -m 755 bin/ibramenu /usr/local/bin/ibramenu
sudo install -D -m 755 -t /usr/local/lib/ibramenu/agents bin/agents/*    # the agent for Linux servers
sudo useradd --system --home-dir /var/lib/ibramenu --shell /usr/sbin/nologin ibramenu
sudo install -m 644 packaging/ibramenu.service /etc/systemd/system/ibramenu.service
sudo systemctl daemon-reload
sudo systemctl enable --now ibramenu
sudo journalctl -u ibramenu     # shows the setup code
```

The service runs as its own user without any rights, and keeps its data in `/var/lib/ibramenu`.

## First setup

1. Open `https://<address of the machine>:8090` in your browser. The first time, the browser warns
   about the certificate that IBRAMENU made for itself: choose **Advanced** and continue. [HTTPS](#https)
   has the details.
2. Enter the **setup code** from the log, and choose a name and a password. The code makes sure that
   nobody else on your network can claim your new installation. A new one is made at every start until there is an
   account.
3. Open **Proxmox** in the menu. Under "Connect a Proxmox server", tick what IBRAMENU may do on the server and press "Show the
   command". Paste the command into the shell of your Proxmox node, as root. It sets up the
   accounts and prints a setup code.
4. Enter the address of the server and paste the setup code. IBRAMENU connects, and the code also
   tells it which certificate the server has, so there is nothing to compare by eye.

### The tour

The first time you sign in, a small panel in the corner offers a tour. It goes from page to page
and says in a sentence or two what each one is for, with the entries of the menu it is talking
about marked. It takes about a minute, the page behind it stays usable, and "Skip the tour" or the
Escape key closes it. On a new installation it ends with the two ways to connect your first
server.

After the tour, **Home** shows an administrator a list called "Getting started": connect a
server, turn on two-factor codes, schedule a regular check, set up alerts and download a backup of
IBRAMENU. Each line is ticked once it is really done, and "Hide this list" removes the list for good.

Everyone gets the tour once, also the people you add later. For a viewer or an operator it
leaves out what only an administrator can do, and it has no list afterwards. Accounts that
existed before an update that brought the tour don't get it by themselves. Anyone can take it
again under **Settings**, **Account**, "Take the tour".

### The menu, and IBRAMENU on a phone

The menu has seven entries: Home, Proxmox, Linux servers, Apps, Maintenance, Activity and
Settings. Pages that belong together share an entry and are tabs under the bar: **Proxmox** has
Servers, Create and Backup Server, and **Settings** has Account, Alerts and Backup.

On a phone or a tablet the menu is a bar at the bottom of the screen, within reach of a thumb. A
phone shows Home, Proxmox, Linux servers and Apps there, and **More** opens the rest. Tables turn
into cards, one for each row, with the buttons at a size for a finger, so nothing has to be
scrolled sideways. Nothing needs to be switched on for this: the page follows the width of the screen.

A server, what is open for it, and a report each have an address of their own, such as
`/linux/3/docker` or `/maintenance/report/12`. A reload comes back to the same place, and the
address can be bookmarked or sent to someone else who can sign in.

### The home page

After you sign in, IBRAMENU opens on **Home**. It shows everything at a glance, and changes nothing:

- **The numbers at the top:** how many servers need attention, how many are online, pending
  updates and how many of them are security updates, guests that no backup job covers, and failed
  backups.
- **Needs attention:** one line for each problem, with the server it is about. A full disk, a
  server that needs a reboot, a failed service, an unhealthy container, an offline node, storage
  that is full, a guest without a backup job and a backup that failed are all listed here.
- **Proxmox and backups:** one line for each Proxmox server, with its nodes, guests, backup jobs,
  the next backup and the last backup that worked. A failed backup stays listed until a later
  backup of the same guest works, or Proxmox drops it from its list of recent tasks.
- **Linux servers:** one line for each server, with the ones that need attention first. Show only
  those, or find a server by name.

The page reads everything again every minute while it is open, and "Refresh" does it now. It only
asks a Linux server what that server allows: with "services" or "docker" off, those columns show a
dash.

### What the setup command does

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
- **Roll back** throws away everything that changed in the guest since the snapshot, and **Delete**
  removes a snapshot for good. Neither can be undone, so both ask you to type the name of the guest
  and your password.
- **Backups** on a guest lists its backups, newest first, and makes one now on a storage that allows
  backups. You choose whether the guest keeps running or is stopped meanwhile. IBRAMENU never removes
  older backups to make room, whatever the storage is set to keep, so watch the space on the storage.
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
  [settings](#settings) change how long, or keep everything.
- "Latest actions" shows who did what and how it ended. If IBRAMENU restarts while Proxmox is still
  working, the action carries on in Proxmox and IBRAMENU picks it up again.
- "Turn off actions" makes IBRAMENU forget the second token. Then delete the token in Proxmox too.
- Do not shut down the guest that IBRAMENU itself runs in, unless you can start it again from Proxmox.

## Create a container or a virtual machine

The Create page makes a new guest on a connected Proxmox server, one step at a time.

Creating needs more rights in Proxmox than starting and stopping, so it has a third token of its
own. It is optional: leave it out, and everything else works as before. Press "Turn on creating"
and enter the token. The setup command above does this for you. By hand, these commands, run on the Proxmox server as root, make one:

```bash
pveum role add IbramenuCreate --privs "VM.Allocate VM.Clone VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.PowerMgmt VM.Backup VM.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use"
pveum user add ibramenu-create@pve
pveum acl modify /vms --users ibramenu-create@pve --roles IbramenuCreate
pveum acl modify /storage --users ibramenu-create@pve --roles IbramenuCreate
pveum acl modify /sdn/zones --users ibramenu-create@pve --roles IbramenuCreate
pveum user token add ibramenu-create@pve create --privsep 0
```

Know what you hand over: Proxmox has one right, `VM.Allocate`, for both creating and deleting a
guest, so a token that can create can also delete on the paths you give it. IBRAMENU itself only
deletes a guest that one of its own runs created, and only when you ask and confirm with your
password. To limit the token, give the role on narrower paths, such as `/storage/local-lvm` for
one storage and `/sdn/zones/localnetwork/vmbr0` for one network. If a right is missing, the step
that needs it fails and names the right and the path.

`VM.Backup` is there for restoring: Proxmox only lets a token read a guest's backup with that
right on the guest and `Datastore.AllocateSpace` on the storage that holds the backup. In Proxmox
the same two rights also allow making and deleting backups of that guest. IBRAMENU never deletes a
backup. If you made the role for an earlier version, restoring is refused until you add the right.
Either run the setup command again from "Change permissions", or add it by hand:

```bash
pveum role modify IbramenuCreate --append 1 --privs VM.Backup
```

If you limited the token to certain storage, it also needs the storage that holds your backups.

- A **container** is made from a container template that you downloaded in Proxmox (a storage, CT
  Templates, Templates). It is never a privileged container. Give it your public SSH key to sign in
  as root. No password is set, so without a key the only way in is `pct enter ID` in the node's shell.
- A **virtual machine** is a full copy of a template that has a Cloud-Init drive, which is how
  Proxmox gives the copy its name, address, sign-in name and SSH key. IBRAMENU does not make the
  template. The form shows these commands with your storage and network filled in, under "How do
  I make a template?". One way to make one from a Debian cloud image, on the Proxmox node:

  ```bash
  wget https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2
  qm create 9000 --name debian-13-template --memory 2048 --cores 2 --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-single
  qm set 9000 --scsi0 local-lvm:0,import-from=$PWD/debian-13-genericcloud-amd64.qcow2
  qm set 9000 --ide2 local-lvm:cloudinit --boot order=scsi0 --serial0 socket --vga serial0
  qm template 9000
  ```

- **A console password** is optional, for virtual machines only. It is a way in through the
  machine's console in Proxmox when the network or your key does not work. IBRAMENU passes it to
  Proxmox once, keeps it encrypted only until then, and never shows or logs it. Use one that you
  use nowhere else, keep SSH on keys only, and change it with `passwd` if it was ever shared.
- **The public SSH key** is the key of the computer you will sign in from: your own computer, or
  the Proxmox server if you work in its shell. Show it with `cat ~/.ssh/id_*.pub` (on Windows:
  `type $env:USERPROFILE\.ssh\id_*.pub`), which finds the key whichever kind it is: a Proxmox
  server usually has `id_rsa.pub` and no `id_ed25519.pub`. If there is none, `ssh-keygen -t ed25519`
  makes one. Paste one whole line. Unless you set a console password, the console in Proxmox does
  not let you sign in to a new virtual machine; use `ssh name@address` from that
  computer. The form explains this under "Where do I get this key?".
- You review everything before anything is sent. Then each step is shown as it happens: create or
  copy, set size and network, grow the disk, start.
- **If a step fails, the run stops there.** The steps before it stay done, and nothing is removed.
  You can try the failed step again (it first looks at what is there, so nothing is made twice),
  keep the guest and finish it in Proxmox, or have IBRAMENU remove it. Removing asks for the name
  of the guest and your password, and only ever deletes the guest that this run created: the run
  writes a mark into the notes of its guest and checks for it first. A guest that someone else
  made with the same ID is left alone.
- A restart of IBRAMENU in the middle loses nothing: a step that Proxmox had accepted is followed
  again.

Use a virtual machine for Docker. Docker inside a container is possible, but an update of
Proxmox or of Docker can break it.

### Set up the new server

Under "After it's created" the form offers to go on once the guest runs, so that you end with a
server you can manage here. It is a choice: "Just create it" leaves the guest untouched.

- IBRAMENU makes a key pair for this run alone and gives the public half to the new guest together
  with your own key. It signs in once over SSH (port 22) from the machine IBRAMENU runs on, as root
  in a container and as your sign-in name with `sudo` in a virtual machine. It runs three fixed
  scripts and nothing else: install the agent, install Docker if you asked for it, remove the key.
  There is no way to type a command of your own.
- The agent is installed with the limit you chose, "read-only" or "manage", exactly as the command
  on the Linux servers page would. The address you enter is how the new server reaches IBRAMENU.
- Docker with Compose comes from Docker's own package source, on Debian and Ubuntu.
- At the end the key's line is removed from the server and the private half is destroyed, also
  when a step failed and you choose "Keep it as is". The run shows the fingerprint of the key
  that the new server presented, and stops if another machine answers at that address later.
- A container may get its address from your network (DHCP): Proxmox tells IBRAMENU which one. For
  a virtual machine with DHCP, Proxmox only knows the address when the template has the QEMU guest
  agent installed and turned on. Without it, the run pauses after the start and asks you for the
  address, which your router lists and the machine prints on its console while it starts. A wrong
  address can be corrected after the agent step fails. A fixed address avoids the question.
- **Docker in a container** needs the setting `keyctl`, which Proxmox lets only root on the node
  change, not a token. The run pauses before the container starts and shows the one command to run
  in the node's shell (`pct set ID --features nesting=1,keyctl=1`), then goes on when you say so.
- The last step looks whether a backup job in Proxmox covers the new guest, and says so if none
  does. It only reads. IBRAMENU does not change your backup jobs.

## Add a Linux server

IBRAMENU reaches a Linux server through a small agent that you install on it. The server appears
under **Linux servers** with its system, uptime, memory, disk and load.
**Services** on a server lists its systemd services, the failed ones first, and shows the latest log
lines of any of them. **Updates** lists the package updates that wait on it. The agent is tested on
Debian and Ubuntu, and needs systemd and `curl`.

1. Open **Linux servers**, check the address under "Add a Linux server", and press **Show the
   command**. The address is how the Linux server reaches IBRAMENU, on port 8443.
2. Run the command on the Linux server, as root or as a user who may use `sudo`. The command uses
   `sudo` only where it is installed, so it also works in a container where you are root and
   `sudo` is missing. It works once, for 15 minutes.
3. The server appears in the list within a minute.

The command ends with what the server allows: `--system read-only --services read-only --docker
read-only`. Change a word to `off` before you run it, and IBRAMENU cannot even look at that part.
A log can hold what a service printed by mistake, such as a password. If that worries you for a
server, set its `services` to `off`.
`manage` allows changes: for `system`, installing updates that you approve, for `services`,
restarting a service, and for `docker`, starting, stopping and updating containers. Afterwards only root on that server can change it, in
`/etc/ibramenu-agent/policy.json`, and a change counts at once. `ibramenu-agent status` shows it.

A Linux server that is a virtual machine or container of a connected Proxmox server says so: "This
is VM 100 on Proxmox node pve1", and the guest's line on the Proxmox page links to its Linux server.
IBRAMENU knows the two as one machine by the hardware address of a network interface, which the
agent reports and Proxmox keeps in the guest's settings. Nothing is set up or saved for it. A guest
is recognised up to a minute after its agent first called, and an agent from before this version
must be updated first.

### Install updates and restart a service

A server that was added with the command as shown only lets IBRAMENU read. To let it change things,
root on that server edits `/etc/ibramenu-agent/policy.json`, for example:

```json
{"system": "manage", "services": "manage", "docker": "off"}
```

- **Updates** shows each waiting package with its installed and its new version, and marks security
  updates. Untick what you want to leave out, press **Install**, and confirm. The server installs
  exactly the versions you saw. If one of them is no longer on offer by then, it installs nothing,
  and you look at the list again. It never removes a package, never installs one that has no
  update waiting, and keeps the settings files that are on the server.
- **Refresh package lists** makes the server look for newer updates (`apt-get update`). IBRAMENU says
  when that last happened.
- **Restart** beside a service stops and starts it, after you confirm.
- One change runs on a server at a time. Each one is listed under "Latest changes" with who asked,
  how it ended and what the server printed, and is in the audit log. It is saved before the server
  is asked, so IBRAMENU can restart in the middle without losing track.
- A change is sent to a server once. If the server never answers, the change is shown as "Outcome
  unknown" after 70 minutes instead of being sent again. Check on the server what happened.
- IBRAMENU does not restart the server. It says when an installed update needs a restart.

### Docker

**Docker** on a server shows what its Docker service runs: Compose projects with their containers,
then the containers without a project. Each container has its state and health, **Details** (why
it stopped, restarts, failing health checks, ports, networks and storage) and **Log** (the latest
200 lines). **Images**, **Networks** and **Volumes** list what the server keeps and which
containers use it. This works with `"docker": "read-only"`, the setting of the command as shown.
It is the same for Docker in a virtual machine, on a physical server and inside a Proxmox
container (LXC): install the agent where Docker runs.

How IBRAMENU reaches Docker:

- The agent's root half asks the Docker service on the server's own socket,
  `/var/run/docker.sock`. The socket is not opened to the network, not mounted into a container,
  and not handed to IBRAMENU. IBRAMENU can only ask the agent for a fixed list of things, and the
  half of the agent that talks to the network cannot open the socket at all.
- A container's environment and command are never read, because passwords are commonly kept
  there. A log can still hold what a container printed by mistake. If that worries you for a
  server, set its `docker` to `off`.
- Details warn about a container that runs privileged or can reach the Docker socket itself.

**Check for image updates** makes the server ask each registry whether it has other content under
the name of an image that a container uses, such as `nginx:1.27`. Nothing is downloaded or
changed. It runs only when you press it, and the questions count towards a registry's limit for
anonymous use. An image from a private registry, one that was built on the server, and one that is
pinned to exact content show as "Unknown".

With `"docker": "manage"` in the server's policy file you can also:

- **Start**, **Stop** and **Restart** a container, or every container of a Compose project. A
  project is started oldest container first and stopped newest first, which is the order Compose
  made them in.
- **Update** the images of a Compose project after a check found newer ones. You approve the
  exact content that the check found. The server asks the registries again, and changes nothing
  if one has something else by then. Otherwise it runs `docker compose pull` and `docker compose
  up --detach` for the services that use those images, with the project's own folder and files.
  Volumes and folders are kept. If the Compose file changed since the containers were made, those
  changes take effect too. This needs the Compose plugin on the server and the Compose file where
  it was. A container without a Compose project is not updated from here.

Nothing is deleted from here: no container, image, volume or network. Every change is asked
before it is done, listed under "Latest changes" and written to the audit log. Docker without
root rights and Podman use another socket and are not supported yet.

### Apps

**Apps** in the menu installs apps from the catalogue on a Linux server that runs Docker and whose
policy file has `"docker": "manage"`. Choose the server, choose an app, fill in its settings and
press **Check**. The server then answers what would happen: the folders and ports the app gets,
the images it downloads, the special access it asks for, and anything that stands in the way,
such as a port that is in use. Nothing changes until you press **Install**. Then the page shows
each step as it runs and says plainly which step succeeded and which failed.

- **Where things are.** An app's data is in `/opt/appdata/<app>/`, where IBRAMENU 2 kept it, with
  a copy of its `compose.yaml` and `.env` beside it for you to read. The files that Docker Compose
  is really given are in `/var/lib/ibramenu-apps/<app>/`, which only root can open, so an app that
  can write to its own folder cannot change how it is started.
- **Passwords and keys** that a recipe calls secrets are made on the server and stay there.
  IBRAMENU never sees them. A password that you type yourself is sent to the server once; the
  saved copy of that request is encrypted and wiped when the server has fetched it.
- **Special access.** Some apps ask for more than a folder and a port: the Docker socket, the
  host's network, a device. A server refuses those until its policy file allows them, for example
  `"app_access": ["docker-socket", "host-network"]`. A value can be narrowed, such as
  `"device:/dev/dri"`. Folders that you choose yourself, such as a media library, must be under
  `/mnt`, `/media` or `/srv`, or under what `"app_folders": ["/data"]` names instead. Both can be
  given when the agent is installed, with `--app-access` and `--app-folders`.
- **When an install fails**, everything stays where it is, so you can read the step that failed,
  change a setting and install again, or remove the app.
- **Change** writes new settings and starts the app again. The previous files are kept first. If
  the app does not answer afterwards, they are put back and the app is started as it was.
- **Update** moves the app to a newer version. A newer version can change the app's data in a way
  the older one cannot read, so going back to the old image alone is often not enough. Before the
  update, IBRAMENU therefore saves a **restore point**: the Compose file and settings the app runs
  with, and a copy of its data. The new images are downloaded first, then the app is stopped for
  the copy, so it is down no longer than the copy takes. If the new version does not answer
  afterwards, the old version, settings and data are put back and the app is started as it was.
- **Undo update** appears on an app that has a restore point. It stops the app, saves what the app
  has now as a restore point of its own, puts the earlier data, version and settings back and
  starts the app. Everything the app saved after the update is replaced, which is why it asks for
  your password, and why an undo can itself be undone. Good to know:
  - The copy covers the app's own storage folders under `/opt/appdata/<app>/` that its recipe
    marks as worth backing up. Folders that you chose yourself, such as a media library, caches,
    and Docker volumes are not copied.
  - Restore points are in `/var/lib/ibramenu-apps/<app>/points/`, which only root can open. The
    check before an update says how large the copy is and how much space is free there, and stops
    if there is not enough room. Untick **Copy the app's data before the update** to update
    anyway: the app is then not stopped for a copy, and an undo only brings back the version and
    settings.
  - The two newest restore points of each app are kept. **Delete this restore point** frees the
    space of one. Removing an app together with its data deletes its restore points too.
  - A restore point is not a backup: it is on the same disk as the app. Keep backing up the server.
- **Remove** stops the app and removes its containers. Its data stays unless you tick **Also
  delete its data** and type your password. Then the app's own folder under `/opt/appdata` and
  its Docker volumes are deleted. A folder that you chose yourself is never deleted.
- **Take over** appears for an app that IBRAMENU 2 installed. The server reads the old `.env` and
  `compose.yaml` as text, never runs them, and shows which values it keeps and which version the
  app moves to. Then it saves the old files, writes the new ones, downloads the images, removes
  the old containers and starts the app on the same data. Nothing is moved, copied or
  overwritten. If the app does not answer, the old files are put back and the old containers are
  started again. Folders outside the app's own folder that the old install used, such as a media
  library, are not carried over by themselves: compare the folders in the check with what the app
  used before. Read the app's note about its version first, and make a backup if it says so.

The server only installs what is in the catalogue that its own agent was built with. If IBRAMENU
has a newer catalogue than a server, the page says so, and that server needs a newer agent first.

### Update the agent

When IBRAMENU has a newer, signed version of the agent than a server runs, the server's card says
so. **Update the agent** needs `"system": "manage"` on that server. Then:

1. The agent fetches the new program and its signature from IBRAMENU.
2. It checks the signature against the project's release key, which is built into every agent, and
   that the version is newer than its own. A program that the project did not sign, one that was
   changed, or an older version is refused. IBRAMENU itself cannot get around this.
3. The running agent starts the new version on trial and watches it. If the new version reaches
   IBRAMENU within three minutes, it takes over. If it stops or stays silent, it is deleted, the
   old agent carries on, and the server's card says that the update was undone and why.

The old program is kept as `ibramenu-agent.old` beside the new one. A server whose system is not
set to `manage` is updated by hand: `uninstall` there, and add the server again.

Agents that were built before the project had a release key have none built in, and never update
themselves: remove such a server and add it again. See "Release key" below.

### Patch several servers in a row

Under **Patch several servers**, **Plan a patch run** asks every connected server that allows
`manage` for its system which updates wait. Untick the servers you want to leave out and start the
run. It then goes through the servers in the order of the list, one at a time:

1. Before the updates it checks that the agent answers, that at least 500 MB are free on the
   disk and that no other program is using the package manager, and notes which services have
   already failed.
2. It installs exactly the versions that the server listed when you planned the run.
3. Fifteen seconds later it checks the server's health: the agent answers, and no service has
   failed that had not failed before. A server gets two minutes to answer.

At the first server that fails a step, the run stops. The servers after it are not touched, and the
run says where it stopped and why. Nothing is rolled back on the server that failed: look at it,
and plan a new run for the rest. **Stop after this server** lets the current server finish and
leaves the others alone. One patch run goes at a time, and it carries on after a restart of
IBRAMENU. A server that keeps its services to itself (`"services": "off"`) is patched without the
check of its services, and the run says so. Put a server that matters less first.

For a server that is a guest of a connected Proxmox server, the plan says when the guest was last
backed up, and points out a backup that is older than a day or missing. Before you start, you can
tick **Take a snapshot … in Proxmox first**. IBRAMENU then takes a snapshot of each of those guests,
named like `patch-20261228-1830`, and starts the run only when every snapshot succeeded. That needs
actions turned on for the Proxmox server. The snapshots stay until you delete them on the Proxmox
page, which is also where you roll a guest back.

The agent calls IBRAMENU, so the Linux server opens no port. To take the agent off a server again,
run `/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` there as root (with `sudo` in front
if you are not root), and remove the server in the
list.

**Port 8443 must be reached directly**, not through a reverse proxy. It encrypts by itself, and the
agent and IBRAMENU recognise each other by their keys. A proxy in between would break that check.
The key of this port is in IBRAMENU's database, encrypted with the key file. If you lose either, every
agent has to be installed again, so back up both.

## Scheduled checks

The **Maintenance** page runs checks at the times you choose, and lists what needs attention. It
also runs [patch windows](#patch-windows), which install updates, and [workflows](#workflows), which chain a snapshot, updates and a check. A check only looks. It asks your servers nothing that they would not answer at their read-only level,
and it cannot change one.

To add one, give it a name and choose:

- **What to check**
  - Health: the agent is connected, the disk is under 90% full, no service has failed, no restart
    is waiting.
  - Updates: how many package updates are waiting, and how many of them are security updates. It
    does not fetch the package lists, so it says when a server's lists are more than a week old.
  - Docker: containers that are unhealthy or keep restarting, and images with a newer version. This
    asks the registries and downloads nothing.
  - Proxmox: nodes that are offline, storage that is unavailable or 90% full, and guests that no
    backup job covers.
- **Which Linux servers**: every one, also the ones you add later, or only the ones you tick.
- **Days, time of day and time zone.** The time is meant in the zone you name, whatever the clock of
  the computer that runs IBRAMENU shows. The page shows the next run in your own time.

**Run now** runs a check at once, whether it is on or off. **Turn off** keeps the schedule and
stops it from running by itself.

Each run is listed under **Latest results** with its report. A report starts with four numbers:
how many servers were checked, how many need attention, how many have something to note and how
many are fine. Below them you choose a view:

- **Needs attention** lists only the servers with a problem, and only their problems.
- **By server** lists every server on one line, the ones with the most to look at first. Press a
  server to see everything that was found on it.
- **By check** groups the findings by health, updates, Docker and Proxmox.

The box beside the views finds a server or a word in the report. **Export** saves the
report as a file on your own computer: a spreadsheet (CSV), text (Markdown) or a PDF.

A server that keeps an area to itself in its policy file is not asked about that area, and the
report says so. The latest 500 results are kept.

What happens in the awkward cases:

- IBRAMENU was not running at the planned time: the check runs once when it is back, however many
  times were missed, and its result says that it ran late.
- The run before is still under way: the new one is listed as "Skipped".
- IBRAMENU restarts during a check: the check starts again from the beginning.
- The clocks go forward and the time of day does not exist that night: it runs that much later. The
  clocks go back and it comes twice: it runs once.
- A check that is not done after 15 minutes is given up, with what it had found.

You read the report on the page, or save it as a file. To be told when a check finds a problem,
add a place on the [Alerts](#alerts) page.

### Patch windows

A patch window installs waiting updates by itself, at a time you choose. Nothing is installed
until you have turned a window on:

- A new window is saved **turned off**, and so is one that you change.
- **Turn on** asks for your password again, so an open browser is not enough.
- It only touches servers whose own policy file says `"system": "manage"`. Only root on a server
  can change that. With "every Linux server", the others are left out and the result says so.

Choose the servers, or every server that allows changes. Servers you tick are patched in the order
you ticked them, so put the one that matters least first. Choose whether it installs **security
updates only** (the default) or everything that waits, the days, the time, the time zone, and how
long the **window** is.

When the window opens, IBRAMENU asks each server to fetch its package lists and reads which
updates wait. Then it starts one [patch run](#patch-several-servers-in-a-row) for the servers that
have some, with exactly those versions. So everything a patch run does applies: one server at a
time, a check before the updates, a health check after them, and a stop at the first server that
fails, with the servers after it not touched.

- **When the window ends**, no further server is begun. The server that is being patched finishes,
  because stopping a package manager halfway does more harm.
- **IBRAMENU was not running** when the window opened: if it is back inside the window, it starts
  with the time that is left. If the whole window passed, the result is "Missed" and nothing is
  installed until the next window. Updates are never installed outside a window.
- **IBRAMENU restarts** during the window: before the updates have started it asks the servers
  again, and after that it follows the same patch run. It never starts a second one for the same
  window.
- **Another patch run is under way**, yours or another window's: the window waits for it. If it has
  not ended when the window does, the result is "Missed".
- **You turn the window off or remove it** while it runs: it stops after the server that is being
  patched.
- A server that is not connected, is busy with another change, or whose package manager is in use
  is left out, and the result names it under "Needs attention".

A patch window **never restarts a server**, and takes no snapshot in Proxmox first: for that, use
a [workflow](#workflows). Its result lists the servers that need a restart to finish their updates.
A window cannot be run by hand: to patch now, use the patch run on the Linux servers page.

### Workflows

A workflow chains steps on each of its Linux servers and ends with one report. Add one on the
**Maintenance** page with **Add a workflow**, and choose at least two of these steps. They always
run in this order:

1. **Snapshot**: a snapshot in Proxmox of each server that is a guest there, taken before anything
   is changed. It is a snapshot like the ones on the Proxmox page: without the memory of a running
   virtual machine. Its name starts with `ibramenu-wf`.
2. **Install updates**: the pending updates of the servers, security updates only or all of them,
   as one [patch run](#patch-several-servers-in-a-row): one server at a time, each checked
   afterwards, and a stop at the first server that fails.
3. **Check**: health, updates and Docker, as a [scheduled check](#scheduled-checks) does, for every
   server of the workflow.

The chain holds for each server by itself:

- A server whose **snapshot could not be taken gets no updates**. The other servers carry on, and
  the report says why: the server is not a guest of a connected Proxmox server, the action token
  lacks `VM.Snapshot`, the storage cannot take snapshots, or the task failed in Proxmox.
- A workflow **never rolls a server back** and never restarts one. The report names each snapshot.
  If the updates broke something, roll back on the Proxmox page, where it asks for your password.
- **Snapshots to keep**: snapshots take up space as a server changes, so a workflow deletes its own
  older ones on each guest and keeps the latest ones, two unless you choose otherwise. It never
  deletes a snapshot that it did not take. You can also have it keep them all.

Like a patch window, a workflow changes servers, so:

- It is saved **turned off**, and so is one that you change. **Turn on** asks for your password.
- **Run now** works whether it is on or off, and asks for your password too.
- It only installs updates on servers whose own policy file says `"system": "manage"`.
- **IBRAMENU was not running** at the planned time: the workflow still starts up to an hour late.
  Later than that, the result is "Missed" and it waits for the next day you chose.
- **IBRAMENU restarts** during a run: it goes on where it was. It takes no snapshot twice and
  starts no second patch run.
- **You remove it, or turn it off** while a run that started by itself is under way: it stops
  after the server that is being patched, and skips the check.
- **Another patch run is under way**: it waits up to two hours, then reports that its updates were
  not installed.

While it runs, the page says which step it is at. The report lists each server with its snapshot,
its updates and what the check found. Alerts for "a patch window or workflow has a problem" tell
you when one failed, was missed or left something to look at.

Which guest a Linux server is, IBRAMENU works out from the hardware address of its network card,
which the server's agent reports. So a managed server that lies about its address can have the
snapshot taken of another guest instead of itself. It cannot make a workflow do anything else.

## Proxmox Backup Server

The Backup Server page shows what a Proxmox Backup Server says about your
backups, so you don't have to open a second interface to know that they are
healthy:

- how full each datastore is, and when the server expects it to be full;
- the last garbage collection, and how much space deduplication saves;
- the verification and prune jobs: their schedule, their last run and how it went;
- the tasks that failed in the last seven days, such as a backup or a sync;
- on request, every backup in a datastore, grouped by guest, with whether it
  was verified, when, and whether it is protected or encrypted.

At the top it says what needs attention: a datastore that is 90% full or
can't be read, damaged chunks, a job that failed, a backup that failed in
the last day, and a datastore that nothing verifies on a schedule.

IBRAMENU only reads there. It never prunes, deletes, verifies or changes
anything on a backup server, and it has no way to: the page only uses
requests that read.

To connect one, create a token that can only look. Run these in the backup
server's shell, as root. The third command prints the token: `tokenid` is the
token ID and `value` is the secret, which is shown only once.

```sh
proxmox-backup-manager user create ibramenu@pbs
proxmox-backup-manager acl update / Audit --auth-id ibramenu@pbs
proxmox-backup-manager user generate-token ibramenu@pbs ibramenu
proxmox-backup-manager acl update / Audit --auth-id 'ibramenu@pbs!ibramenu'
```

The role Audit holds the privileges Sys.Audit and Datastore.Audit. In Proxmox
Backup Server a token never has more than its user, so both get the role.
Then open Backup Server in IBRAMENU, enter the address (port 8007 unless you
say otherwise), the token ID and the secret, and confirm the certificate's
fingerprint, which the backup server shows under Dashboard, Show Fingerprint.
The secret is saved encrypted, like the tokens of your Proxmox VE servers.

To limit IBRAMENU to one datastore, give the role on `/datastore/NAME`
instead of `/`. It then can't list the tasks, and the page says so.

Restoring is done from the Proxmox page, where a backup on a Proxmox Backup
Server storage is listed with the guest's other backups.

## Usage graphs

IBRAMENU keeps a week of how busy your servers were, and draws it:

- On the Proxmox page, under the nodes, press **Show graphs**. Choose the nodes (processor and
  memory), the storage (how full it is) or one guest (processor and memory). The page remembers
  that you opened the graphs.
- On the Linux servers page, press **Usage** on a server: load, memory and the disk that holds `/`.
  "Load per CPU" is the 1-minute load average divided by the number of processors, so 1.00 means
  that every processor is busy.

Choose **24 hours** or **7 days**. Move the pointer over a graph, touch it, or use the arrow keys
to read one moment. A gap in a line means that nothing was recorded: IBRAMENU was off, the server
didn't answer, or the guest wasn't running.

It asks nothing extra of your servers. Every five minutes it writes down what it reads anyway, and
it deletes what is older than seven days. That is about 36 KB in the database for each node, guest,
storage or Linux server, so around 2 MB for a homelab with 50 of them. Over 7 days each point is
the average of half an hour, so a short peak looks lower there than in the 24 hours.

## Alerts

The **Alerts** page, under **Settings**, sends a message to Discord or by email when something needs attention. Nothing
is sent until you add a place there. For each place you choose what it is told about:

- **A backup fails**: any backup on a connected Proxmox server, whether a backup job, IBRAMENU or
  someone in Proxmox started it. A backup that ended with warnings was still made, and is not
  reported. Backups that failed before you turned this on are not reported either.
- **A Linux server stops responding**: its agent has not connected for 5 minutes. A reboot after
  updates is over before that, so it sends nothing.
- **A Proxmox server or node stops responding**: IBRAMENU cannot reach the server, or a node of
  the cluster is offline, for 3 minutes.
- **A scheduled check finds a problem**: the alert lists what needs attention. This is how you
  hear of a full disk, a failed service or security updates, so add a
  [scheduled check](#scheduled-checks) for them. A check that you start with Run now is reported too.
- **A patch window or workflow has a problem**: it failed, was missed, or left a server that needs
  a reboot or other attention. One that went through without trouble sends nothing.

Each problem is sent once, not once a minute. When a server or node is back, you are told that as
well, with how long it was away. IBRAMENU looks once a minute. After a restart of IBRAMENU it
starts counting again, so servers that were silent while it was off are not all reported at once.

**Discord.** In Discord, hover over the channel, select the cog (Edit Channel), then Integrations,
Webhooks, New Webhook, and Copy Webhook URL. Paste that on the Alerts page. Only addresses at
discord.com are accepted. Anyone who has the address can post to the channel, so IBRAMENU
encrypts it with the key file and never shows it again.

**Email.** Enter your provider's outgoing mail server (SMTP), such as `smtp.gmail.com`, with
STARTTLS on port 587 or TLS on port 465, your user name, and the address to send from and to.
Gmail, Outlook, iCloud and most others want an **app password** here, which you create in the
security settings of your account. The password is encrypted with the key file and never shown
again. It is only ever sent to the mail server you entered it for: change the server or the user
name and IBRAMENU asks for it again. IBRAMENU does not send a password over an unencrypted
connection, and it does not accept a mail server whose certificate your system does not trust.
"None" is for a relay on your own network that asks for no sign-in.

**Send a test** sends a message now and says why if that fails. Do this once after adding a place.

If a place does not answer, IBRAMENU tries again after 30 seconds, 2 minutes and 10 minutes, and
then gives up on that alert. **Recent alerts** lists the last alerts with where each went, and why
one was not sent. An alert that waits when IBRAMENU stops is sent after the next start.

An alert names your servers and says what is wrong with them. Discord alerts pass through
Discord, and everyone who can read the channel sees them. Email travels like any other email.
IBRAMENU can only send an alert while it is running and can reach the internet, so it cannot tell
you that the computer it runs on is off.

## People and roles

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
refused change is written to the audit log.

Roles in IBRAMENU are separate from what IBRAMENU itself may do on a server. An operator can only
start a guest if the Proxmox connection has actions turned on, and only restart a service if that
server's agent allows it.

If you updated from a version without roles, every account that existed is an administrator, so
nothing changes for you.

## Who can open it

After installing, every computer on your network can open IBRAMENU on port 8090, like most apps of
this kind. The connection is encrypted with HTTPS, which IBRAMENU sets up by itself (see
[HTTPS](#https) below). Still, keep it on a network you trust or behind a VPN, and never open the
port to the internet.

To let only this machine connect, for example because a reverse proxy on it is the way in:

- With Docker, add `IBRAMENU_BIND=127.0.0.1` to a file named `.env` beside `compose.yaml` if the
  proxy runs on the same machine, or remove the `ports` lines if it shares a Docker network with
  IBRAMENU. Then run `docker compose up -d`. `IBRAMENU_PORT` changes the port.
- Without Docker, run `sudo systemctl edit ibramenu`, add the two lines below, and restart the
  service.

  ```
  [Service]
  Environment=IBRAMENU_LISTEN=127.0.0.1:8090
  ```

With the port closed like this, you can still reach it without a proxy through a tunnel from your
own computer: `ssh -L 8090:127.0.0.1:8090 <user>@<address of the machine>`, then open
<http://127.0.0.1:8090>. A connection from the machine itself needs no HTTPS, so there is no
warning.

## HTTPS

IBRAMENU encrypts the web interface by itself. Nothing needs to be set up, and the address and
port stay the same: port 8090 answers both `https://` and `http://`, and a browser that comes
over `http://` is sent on to `https://`.

**The first time, your browser shows a warning** such as "Your connection is not private". That
is expected. On its first start IBRAMENU makes its own certificate, and no browser knows it yet.
Choose **Advanced**, then **Proceed** (Chrome, Edge), **Accept the Risk and Continue** (Firefox)
or **visit this website** (Safari). The browser remembers your choice. IBRAMENU shows a page that
explains this before the warning comes.

To be sure that the warning is about your IBRAMENU and nobody in between, compare fingerprints.
Click the warning's certificate details in the browser, and look for the SHA-256 fingerprint. On
the machine that runs IBRAMENU, show the real one:

```bash
docker compose exec ibramenu /ibramenu certificate      # with Docker
sudo -u ibramenu IBRAMENU_DATA_DIR=/var/lib/ibramenu ibramenu certificate   # without Docker
```

The same fingerprint is in the log at every start. If both match, the connection is yours. If the
browser ever warns again without a reason, compare again before you continue. One reason is
normal: the certificate is valid for a little over two years, and IBRAMENU replaces it a month
before it ends.

The certificate and its key are in the folder `https` of the data folder. Delete the folder and
restart to get a new one.

### Use your own certificate

With a certificate that your devices already trust, there is no warning at all. Any certificate
in PEM form works: from Let's Encrypt, from your VPN's certificate command, from your own
certificate authority or from `mkcert`. Point IBRAMENU at the certificate (with its chain) and
its key, and open IBRAMENU by a name that the certificate is for:

- With Docker, put this in a file named `compose.override.yaml` beside `compose.yaml`, then run
  `docker compose up -d`. User `65532` must be able to read both files.

  ```yaml
  services:
    ibramenu:
      volumes:
        - /folder/with/your/certificate:/certificates:ro
      environment:
        IBRAMENU_HTTPS_CERT: /certificates/fullchain.pem
        IBRAMENU_HTTPS_KEY: /certificates/privkey.pem
  ```

- Without Docker, run `sudo systemctl edit ibramenu`, add the lines below, and restart the
  service. The user `ibramenu` must be able to read both files.

  ```
  [Service]
  Environment=IBRAMENU_HTTPS_CERT=/etc/ibramenu/fullchain.pem
  Environment=IBRAMENU_HTTPS_KEY=/etc/ibramenu/privkey.pem
  ```

When the files change, for example after a renewal, IBRAMENU uses the new ones within a minute,
without a restart. If the new files can't be read, it keeps the previous certificate and says so
in its log.

#### Make browsers always use HTTPS

With your own certificate, you can add the setting `IBRAMENU_HTTPS_ALWAYS=on`, next to the two
above. IBRAMENU then tells every browser that opens it to use HTTPS for its name from then on
(this is called HSTS). After that, typing the address without `https://` never sends anything
unencrypted, even on a network where someone is trying to get in between.

It is off by default, because a browser applies it more widely than you might expect:

- It counts for the **name**, on **every port**. If other apps on the same name are opened over
  plain HTTP, such as `http://server.example.net:8989`, browsers that have opened IBRAMENU will
  insist on HTTPS for them too, and they stop opening. Turn it on only if IBRAMENU has a name of
  its own, or everything on that name uses HTTPS.
- Each browser remembers it for 30 days after its last visit. Turning the setting off, or turning
  HTTPS off, doesn't make browsers forget sooner.
- It has no effect when IBRAMENU is opened by an IP address, and IBRAMENU refuses to start with
  it when it uses the certificate it made itself: browsers ignore it for a certificate they warn
  about.

Behind your own reverse proxy with HTTPS, set this in the proxy instead.

If you'd rather tell your devices to trust the certificate that IBRAMENU made, add the names and
addresses that you open IBRAMENU by to the setting `IBRAMENU_HTTPS_NAMES`, such as
`ibramenu.lan,192.168.1.20`, restart, and import `https/certificate.pem` from the data folder
into the device. It is a certificate for this one server and can't vouch for any other site.
Not every phone accepts a certificate like that; your own certificate is the surer way.

### Behind a reverse proxy

A reverse proxy such as Caddy, Traefik, Nginx Proxy Manager or SWAG that passes requests on to
`http://…:8090` **keeps working as it is**. IBRAMENU recognises a proxy by the headers that
proxies add (`X-Forwarded-For`, `X-Forwarded-Proto` and the like), or by its address when
`IBRAMENU_TRUSTED_PROXIES` names it, and answers it over plain HTTP as before. Your proxy's own
HTTPS protects the way to the browser. You can also point the proxy at `https://…:8090`; it then
has to accept IBRAMENU's own certificate.

If the proxy adds no such header (a bare `proxy_pass` in Nginx, for example), browsers get sent
to an address that does not exist. Then name the proxy in `IBRAMENU_TRUSTED_PROXIES`, or add
`proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` to it.

Tell IBRAMENU which address the proxy calls from in any case, with the setting
`IBRAMENU_TRUSTED_PROXIES`: `127.0.0.1` for a proxy on the same machine, or the network that the
proxy's container is on, such as `172.18.0.0/16`. With Docker it goes in the `.env` file, and
without Docker in another `Environment=` line. IBRAMENU then counts each person's wrong sign-in
attempts for their own address, as the proxy reports it in the `X-Forwarded-For` header, and its
log names that address. Without the setting, everyone behind the proxy counts as the proxy, so
anyone who can reach it can make you wait to sign in by guessing wrong. Name only your own proxy:
whoever can call IBRAMENU from a named address can claim to be any address.

When a page reaches the browser without encryption anyway, a bar at the top says so.

### Turn it off

Set `IBRAMENU_HTTPS=off` (with Docker in the `.env` file, and you need the current
`compose.yaml`; without Docker in an `Environment=` line) and restart. Port 8090 then answers
plain HTTP only, as it did before 3.0.0-preview.2, and your password crosses the network
unencrypted unless something else protects it.

The port for agents, 8443, is separate. It has always encrypted by itself, and nothing here
changes it or the servers that are connected.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `IBRAMENU_LISTEN` | `127.0.0.1:8090` | Address and port of the web interface |
| `IBRAMENU_DATA_DIR` | `data` | Folder that holds the database |
| `IBRAMENU_AGENT_LISTEN` | `0.0.0.0:8443` | Address and port that the agents of Linux servers call. `off` turns it off |
| `IBRAMENU_AGENT_DIR` | `agents` beside the program | Folder with the agent programs that Linux servers download |
| `IBRAMENU_KEY_FILE` | `secret.key` in the data folder | Key that encrypts saved API tokens. Keep it elsewhere if copies of the data folder must not contain it |
| `IBRAMENU_HTTPS` | `on` | `off` turns IBRAMENU's own HTTPS off. See [HTTPS](#https) |
| `IBRAMENU_HTTPS_CERT`, `IBRAMENU_HTTPS_KEY` | none | Your own certificate (with its chain) and its key, as PEM files. Without them IBRAMENU makes a certificate for itself |
| `IBRAMENU_HTTPS_ALWAYS` | `off` | `on` tells browsers to always use HTTPS for IBRAMENU's name, on every port, for 30 days. Needs your own certificate. See [Make browsers always use HTTPS](#make-browsers-always-use-https) |
| `IBRAMENU_HTTPS_NAMES` | none | More names and addresses for the certificate that IBRAMENU makes, separated by commas, such as `ibramenu.lan,192.168.1.20` |
| `IBRAMENU_KEEP_HISTORY_DAYS` | `90` | How many days finished jobs, patch runs and create runs stay on the Activity page, with what the servers printed. `0` keeps them forever |
| `IBRAMENU_KEEP_AUDIT_DAYS` | `365` | How many days the audit log goes back. `0` keeps it forever |
| `IBRAMENU_TRUSTED_PROXIES` | none | Addresses or networks of your reverse proxies, separated by commas, such as `127.0.0.1,172.18.0.0/16`. Only from these is the `X-Forwarded-For` header believed |

The container image and the service file set the first two for you. Started by hand, as with
`make run`, only the machine itself can open it.

## Look after it

### Back up and restore from the web page

Open **Settings**, then the **Backup** tab.

**Download a backup** gives you one file, `ibramenu-backup-DATE.ibramenu`, with everything
IBRAMENU keeps: the account, the connections to Proxmox and Linux servers with their saved tokens,
schedules, the history, and the HTTPS certificate IBRAMENU made. Your guests, your apps and
their data are not in it. IBRAMENU keeps running meanwhile.

- You choose a **backup password** of at least 12 characters. The whole file is encrypted with
  it (AES-256, key from Argon2id), and nothing in it can be read without it. Whoever has the file
  and the password can reach your connected servers, so keep them in different places, and keep
  the password in a password manager. A lost backup password can't be recovered.
- IBRAMENU asks for your account password again, and for a two-factor code if you use them.
- Every download is in the audit log. No copy of the backup stays on the server.

**Restore from a backup** replaces everything IBRAMENU keeps with the contents of such a file.

1. Choose the file and enter its backup password, your current password, and tick the box.
2. IBRAMENU checks the file first. A wrong password, a damaged file or a backup from a newer
   version changes nothing.
3. IBRAMENU restarts by itself, which takes a few seconds, and everyone has to sign in again
   with the account from the backup.

The data from before the restore is kept in the folder `before-restore` of the data folder
until the next restore, in case you picked the wrong file. To go back to it, stop IBRAMENU, move
those files back to where they were, and start it again. Delete the folder once you're happy.

**Moving to a new machine, or starting again after a loss:** install IBRAMENU, open it, and on
the setup page choose **Restore from a backup instead**. It asks for the setup code from the
server's log, the file and its backup password. Things to know:

- The backup may be older than this IBRAMENU, not newer. Its database is updated at the restart.
- Linux servers find IBRAMENU by the address they were added with. If the new machine has another
  address, remove and add them again. Servers that were added after the backup was made are not
  known any more, so add those again too.
- Your browser may warn about the certificate once more, because the one from the backup
  replaces the one the new installation made. If you use your own certificate
  (`IBRAMENU_HTTPS_CERT`), it is not in the backup: it stays where you keep it.
- If the key file is kept outside the data folder (`IBRAMENU_KEY_FILE`), a restore replaces it
  there, and the backup contains it.

IBRAMENU does not make backups on a schedule yet, so download one after changes that matter.

### Back up the data folder by hand

The other way is to **back up** the whole data folder while IBRAMENU is stopped. It holds the database and the key
file, and you need both: without the key file, Proxmox connections have to be added again,
and two-factor codes have to be turned off with `ibramenu reset-password` and set up again.

```bash
# Docker
docker compose stop
docker run --rm -v ibramenu-data:/data:ro -v "$PWD":/backup alpine tar czf /backup/ibramenu-backup.tar.gz -C /data .
docker compose start

# Without Docker
sudo systemctl stop ibramenu
sudo tar czf ibramenu-backup.tar.gz -C /var/lib/ibramenu .
sudo systemctl start ibramenu
```

The Docker commands here are for the image, whose volume is `ibramenu-data`. If you built from
the code, the volume is `platform_ibramenu-data`: use that name instead.

The backup contains the key, so keep it as safe as a password.

**Restore** a backup into an empty data folder while IBRAMENU is stopped. Use the same version of
IBRAMENU that made the backup, or a newer one.

```bash
# Docker
docker compose down
docker volume rm ibramenu-data
docker compose create
docker run --rm -v ibramenu-data:/data -v "$PWD":/backup alpine sh -c "tar xzf /backup/ibramenu-backup.tar.gz -C /data && chown -R 65532:65532 /data"
docker compose start

# Without Docker
sudo systemctl stop ibramenu
sudo find /var/lib/ibramenu -mindepth 1 -delete
sudo tar xzf ibramenu-backup.tar.gz -C /var/lib/ibramenu
sudo chown -R ibramenu:ibramenu /var/lib/ibramenu
sudo systemctl start ibramenu
```

Your account, the Proxmox connections and the audit log come back. If you have no backup, a fresh
install only costs you the setup and adding the connections again, because IBRAMENU keeps nothing
else.

**Update** the image with `docker compose pull` and `docker compose up -d`. A build from the
code is updated by getting the new code and building again. The database is updated at the next start.

An older version refuses to open a database from a newer one. So before an update changes the
database, IBRAMENU keeps a copy of it as it was, in the folder `before-update` of the data folder.
It holds one copy: the next update that changes the database replaces it. A
[backup](#back-up-and-restore-from-the-web-page) of your own is still worth making, because that
copy sits on the same disk.

```bash
# Docker, from the image
docker compose pull
docker compose up -d

# Docker, from the code
git pull
docker compose up -d --build

# Without Docker
git pull
make build
sudo install -m 755 bin/ibramenu /usr/local/bin/ibramenu
sudo systemctl restart ibramenu
```

**Go back to the version before** if an update went wrong. Stop IBRAMENU, put the copy from
`before-update` in place of the database, and start the older version. What you changed since the
update is lost.

```bash
# Docker: stop it, put the copy back, then start the older version by its number
docker compose down
docker run --rm -v ibramenu-data:/data alpine sh -c \
  'cd /data && cp before-update/ibramenu.db ibramenu.db && rm -f ibramenu.db-wal ibramenu.db-shm && chown 65532:65532 ibramenu.db'
IBRAMENU_VERSION=3.0.0-preview.1 docker compose up -d

# Without Docker: install the older program first, then
sudo systemctl stop ibramenu
cd /var/lib/ibramenu
sudo -u ibramenu cp before-update/ibramenu.db ibramenu.db
sudo rm -f ibramenu.db-wal ibramenu.db-shm
sudo systemctl start ibramenu
```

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

**Remove it** with `docker compose down --volumes`, or by stopping the service and deleting
`/var/lib/ibramenu`, the service file and the program. Then delete the API token in Proxmox.

## What it does not do yet

- It cannot restore a backup over a guest that exists, restore a backup of a guest that is no
  longer there, or restore a privileged container (Proxmox keeps that for root). It cannot delete
  backups, change backup jobs, or change guests that exist. That comes in later milestones.
- Restoring a backup as a new guest has only run in the tests so far, not on a real server.
- Everything on these pages has had one full test on a real server: one node with Proxmox VE 9.
  That is one server, so try a new kind of action on a guest or a server that does not matter
  first. Proxmox VE 8, clusters, a node that is off and ARM servers have only run in the tests.
- When it creates a guest, it does not download container templates or make templates for virtual
  machines (the page shows the commands), sets no password (SSH key only; `pct enter` for a
  container), one network card, IPv4 only, and no pools. Apps are added afterwards, on the Apps
  page. Create runs are not on the Activity page yet, but they are in the audit log.
- On Linux servers it installs updates, alone or as a patch run over several servers, and restarts
  services. It cannot yet start or stop a service or restart a server, also not on a schedule.
  A patch window takes no snapshot in Proxmox before it starts, but a [workflow](#workflows) does.
  A workflow's steps are fixed (snapshot, updates, check): it cannot yet back up a guest, update
  apps or restart a server, and it never rolls back by itself. A patch run always follows the order of the list.
- An agent that was installed from a build of the code made before 28 December 2026 has no
  release key built in and never updates itself. Run `uninstall` on that server and add it again.
- Going back after a failed update of an app has only run against a stand-in for Docker.
  Traefik, SWAG and Cloudflare Tunnel have not run with a real domain.
  An app whose record on the server was lost cannot be attached again from the web interface, and
  an app's storage folders cannot be moved from there.
- Updates work with `apt`, so on Debian, Ubuntu and their relatives.
- Alerts go to Discord and email. ntfy, Telegram and other places come later. Sending to a real
  Discord channel and through a real mail provider has not been tried yet: both have only run
  against stand-ins in the tests. An alert has no link back to IBRAMENU, and there is no alert
  yet for a guest that stops or for a certificate that runs out.
- It does not back itself up on a schedule or to another place: a backup is a file you download.
- The Backup Server page has only run against a stand-in built from Proxmox Backup Server's
  published API, not against a real backup server yet. It shows nothing about tape, sync jobs
  (apart from ones that failed) or remotes, and it is not part of the scheduled check or the
  alerts yet.
- No single sign-on, no passkeys or security keys. The three [roles](#people-and-roles) are fixed:
  there are no roles of your own, and a role counts for every server, not for some of them.
- The usage graphs go back seven days, not further. They show no network or disk activity, no
  disk of a guest, and for a Linux server the load, not the processor use.
- IBRAMENU does not fetch a certificate from Let's Encrypt by itself. Without your own certificate,
  browsers warn once about the one it made.
- Behind a reverse proxy, everyone shares one address, so one person's wrong sign-in attempts make
  others wait too, unless `IBRAMENU_TRUSTED_PROXIES` names the proxy.

Found a problem? Open an [issue](https://github.com/ibracorp/ibramenu/issues). For a security
problem, please use [private reporting](https://github.com/ibracorp/ibramenu/security/advisories/new)
instead.

## How sign-in works

- Passwords are saved as Argon2id hashes, and sessions as SHA-256 hashes. A session lasts seven days.
- After five wrong attempts, an address waits a minute, and then longer each time, up to 15 minutes.
- A new password is only accepted together with the current one, with the same limit on wrong
  attempts. It ends every other session, so a device that was signed in with the old password is
  not any more.
- Two-factor codes follow RFC 6238 (SHA-1, six digits, 30 seconds), which every authenticator app
  supports. The code before and after the current one is accepted too, and each code works once.
  The shared secret is encrypted with the key file, and recovery codes are saved as SHA-256 hashes,
  so a copy of the database alone gives neither.
- Wrong codes are counted for the account, not the address, with the same waits as wrong passwords.
  They are only checked after the right password, so a stranger cannot make you wait.
- Turning two-factor codes on ends every other session, because those only needed the password.
- `ibramenu reset-password` also turns two-factor codes off. It is the last way in, and it only
  works for someone who can already read the database and the key file.
- Changes that another website asks for in your browser are refused.
- The API is closed by default. New routes go in `private` in `internal/server/server.go`, with
  `s.route`, which takes the least [role](#people-and-roles) that may use the route. The role is
  read from the database for every request, so a changed role or a removed account counts at once.
  `TestWhoMayChangeWhat` lists what a viewer and an operator may change, and fails for a new route
  that is not on it; `TestRolesOnEveryRoute` asks for every route as each role.
- Changes to the accounts (add, role, reset, remove) need the administrator's own password again.
  The last administrator cannot be demoted or removed.

## How Proxmox connections work

- IBRAMENU reads Proxmox through its API with an API token. That token is only used to read, so it
  needs no more than the `PVEAuditor` role.
- Actions use a second token, which is asked for separately and only needs the rights `VM.PowerMgmt`,
  `VM.Snapshot`, `VM.Snapshot.Rollback`, `VM.Backup` and `Datastore.AllocateSpace`.
  One with more rights is only accepted after a warning that lists them. It is used for the action
  itself and to ask Proxmox how the task ended, and for nothing else.
- Before an action, IBRAMENU asks Proxmox where the guest is and what state it is in. It refuses
  templates, guests on a node that is off, and a second action while one is running for the same guest.
- Rolling back to a snapshot and deleting one check your password again on the server, with the same
  limit on wrong attempts as signing in, and compare the name you typed with the name Proxmox reports.
  Neither the password nor what you typed is saved.
- A backup is asked for with `remove=0`, so Proxmox deletes nothing, and with zstd compression. The
  storage is checked first: it must allow backups and be available on the node of the guest.
- A restore is asked for with a new ID that IBRAMENU has checked is free, and never with `force`,
  so Proxmox itself refuses to replace a guest. `unique=1` gives the copy new MAC addresses. The
  backup must be one that Proxmox lists for that guest, the storage must hold disks on its node,
  and the create token is the only one used. The new guest is not started.
- Every action is saved in the `jobs` table before Proxmox is asked, together with the name Proxmox
  gives its task. After a restart, IBRAMENU asks Proxmox about every job that was still running. A job
  that was cut off before Proxmox answered is shown as "Unknown", with a hint to check in Proxmox.
- A token that can do more than read is only accepted after a warning that lists what it can do.
- Proxmox makes its own certificate. You confirm its fingerprint once, and from then on IBRAMENU only
  talks to a server with exactly that certificate. The token is never sent before that check.
- The secret of a token is encrypted with the key file, and never shown again.
- The overview comes from three read-only requests to Proxmox for each server (`/cluster/resources`,
  `/cluster/backup` and `/cluster/backup-info/not-backed-up`), repeated every 30 seconds while the
  page is visible. Nothing from it is saved.
- "Needs attention" lists nodes that are offline, storage that is not available or at least 90% full,
  and guests that no backup job covers. Templates are not counted.
- The `audit_log` table records who signed in, who connected or removed a server, who turned actions
  on or off, and every action on a guest: when it was asked for or refused, and how it ended.

## Release key

Agents only update themselves to programs signed with the project's release key. Its private half
is kept offline by whoever publishes IBRAMENU. It is never on GitHub and never on an IBRAMENU
server. Its public half is in `release/public-key` and is built into every agent.

A release is signed on the publisher's own computer. The build on GitHub then makes the same
agents again, byte for byte, and only puts them in the image when they fit those signatures. So
the image holds signed agents, and GitHub never sees the key. How that works, and the steps for
making the key and signing a release, are in [release/README.md](release/README.md).

To try agent updates with a key of your own:

```sh
go run ./cmd/ibramenu-release keygen ~/my-test.key   # prints the public half
make build VERSION=3.0.1 RELEASE_PUBLIC=<the public half> RELEASE_KEY=~/my-test.key
```

Each program in `bin/agents` gets a `.sig` file beside it, which IBRAMENU hands out with the
program. Several public halves, separated by commas, are accepted, so a key can be replaced over
two releases.

The container image gets a statement of its own, signed by GitHub, that says which run of the
release workflow built it and from which commit. It starts with the preview after
`3.0.0-preview.1`, and has not run for a real release yet. With the GitHub command line you can
check an image before you run it:

```sh
gh attestation verify oci://ghcr.io/ibracorp/ibramenu:3.0.0-preview.2 --owner ibracorp
```

The build steps on GitHub and the images the build starts from are named by their exact
contents, not by a tag that can be moved. To move to a newer one, change the version in the
comment and the long number together.

## How the agent for Linux servers works

- The agent is one program, `ibramenu-agent`, that runs as two processes. The half that talks to the
  network runs as the user `ibramenu-agent`, with no rights. The half that does the work runs as root
  and never touches the network. It checks every request, also those from its own other half.
- What a server allows is in `/etc/ibramenu-agent/policy.json` on that server, with one level for its
  system, its services and Docker: `off`, `read-only` or `manage`. The root half reads it for every
  request. Nothing that IBRAMENU sends can change it. Without the file, everything is read-only.
- The agent only carries out operations from a fixed list in `internal/agent/ops`. So far that is
  `agent.info` (its version and what the server allows), `system.info` (a chosen set of facts
  about the system), `services.list` and `service.logs` (the latest lines of one service, at most
  1000 lines and 200 KB), `updates.list`, and three that need `manage`: `updates.refresh`,
  `updates.install` and `service.restart`. It never runs a command that IBRAMENU sends, and never
  uses a shell.
- `updates.install` takes package names and versions, and checks them against what the server's own
  package manager offers at that moment. Only an upgrade of an installed package to exactly the
  offered version passes. So it cannot be used to install another package, to downgrade one, or to
  pass an option to `apt-get`.
- Apps are seven more operations: `apps.list`, `apps.plan` and `apps.progress` need Docker
  `read-only`, `apps.apply`, `apps.remove`, `apps.undo` and `apps.point.remove` need `manage`. An
  undo names an app and one of its restore points, and nothing else: the Compose file it starts
  the app from is the one the agent wrote itself before the update, kept where only root can reach
  it, and the data is unpacked through `os.Root` into the app's own folder. The catalogue is built
  into the agent.
  A request names an app, the fingerprint of the recipe that the person was shown, and values for
  the settings that the recipe declares. It cannot carry a Compose file, an image, a command, a
  secret or the place of a storage folder, and the agent refuses it when its own recipe has
  another fingerprint. Docker Compose is only given files from `/var/lib/ibramenu-apps`, which
  the agent wrote itself. Everything written inside an app's folder goes through `os.Root`, so a
  link that an app planted there leads nowhere. Special access and the folders a person may
  point an app at are limited by `app_access` and `app_folders` in the policy file.
- Changes are saved in the table `linux_jobs` before the agent is asked, and are handed to the agent
  once. The agent keeps calling IBRAMENU while a change runs, and delivers the outcome when it can.
- The agent does not restart its own service.
- `agent.update` is the one operation where the network half does more than pass a request on: it
  fetches the program and its signature into its own folder. The root half reads those two files
  without following links, checks the signature on what it read, and only then saves the program in
  root's folder. The check is in `internal/agent/release`: Ed25519 over a manifest with version,
  kind of processor, size and SHA-256.
- The watchdog is the old agent itself. It stops both of its halves, runs the new program as a
  child, and waits for the new network half to say that IBRAMENU answered it. Then it moves the new
  program into place and continues as that program, in the same process, so systemd sees no stop.
  After a power cut in the middle the old program starts, because it was never moved.
- A patch run is saved in `linux_patch_runs` and `linux_patch_steps`. Every two seconds IBRAMENU
  looks at the saved state and takes the next step, so nothing about a run is kept only in memory.
- A server is added with a single-use code. IBRAMENU keeps only the hash of the code. The agent
  makes its own key on the server, checks the key of IBRAMENU before it sends the code, and from then
  on each side recognises the other by its key alone. There is no certificate authority.
- After ten wrong codes, everyone waits a minute. Removing a server makes IBRAMENU forget its key.
- What an agent says about its server is saved in a fixed form, and only the facts IBRAMENU knows.
- Services and logs are asked for when you open them, and are not saved. The name of a service is
  checked by IBRAMENU and again by the agent, and is passed to `journalctl` as one argument.
- The same operations can be run on the server itself: `echo '{"op":"system.info"}' | sudo
  ibramenu-agent op`, with the same checks. A later SSH or Ansible carrier would use this.
- A break-in to IBRAMENU can still do whatever a server's policy allows. That is why the default is
  read-only.

## Work on it

You need Go 1.27, Node.js 24 and `make`. `make run` builds and starts it on <https://127.0.0.1:8090> (plain `http://` also works from the machine itself).

| Command | What it does |
|---|---|
| `make test` | Checks and tests the server and the web interface |
| `make build` | Builds one program, `bin/ibramenu`, with the web interface inside, and the agents in `bin/agents` |
| `./test-app.sh` | Tests the program that `make build` made, including a restart in the middle of an action |
| `go run ./internal/proxmox/proxmoxtest/fakeproxmox` | Runs a fake Proxmox server to try IBRAMENU with, and prints what to enter |
| `./test-browser.sh` | Starts the demo and opens every page in a real browser, on a desktop in dark and light and on a phone: browser errors, the layout, the accessibility scan, and moving between pages. The first time, run `npm ci && npx playwright install chromium` in `browser-test` |
| `./test-agent.sh` | Tests the agent and the program in disposable Debian and Ubuntu containers. Needs Docker |
| `sudo ./test-agent-machine.sh` | Runs the real install command with systemd on this machine. Only for a throwaway machine |
| `./test-image.sh` | Builds the container image and tests it |
| `release/rehearse.sh` | Goes through a whole release with a throwaway key, and publishes nothing. Needs Docker |
| `cd web && npm run dev` | Shows changes to the web interface at once. Keep `./bin/ibramenu` running beside it |

| Folder | What is in it |
|---|---|
| `cmd/ibramenu` | Starts and stops the server. Also `reset-password`, `healthcheck` and `version` |
| `internal/config` | Settings needed at start-up |
| `internal/auth` | First setup, passwords, two-factor codes and sessions |
| `internal/secrets` | Encrypts API tokens and two-factor secrets with the key file |
| `internal/proxmox` | Connections to Proxmox VE servers. `proxmoxtest` is a fake server for tests |
| `cmd/ibramenu-agent` | The agent for Linux servers |
| `cmd/ibramenu-release` | Makes the release key, signs agent programs and checks the signatures. Not part of an installed IBRAMENU |
| `release` | How a release is made: the agent build, the signatures, and the compose file for the image |
| `internal/agent` | What the agent is made of: the fixed list of operations (`ops`), the policy file, keys, and its two halves |
| `internal/hosts` | The list of Linux servers, the port their agents call, and the install script |
| `internal/store` | The SQLite database. To change it, add the next numbered file in `migrations`, and never edit one that was released |
| `internal/server` | The API and the web interface |
| `web` | The web interface, in React and TypeScript |
| `packaging` | The systemd service file |

Please send pull requests for 3.0 to `v3`, not `main`.
