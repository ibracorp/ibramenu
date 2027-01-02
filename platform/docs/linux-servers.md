# Linux servers

## Add a Linux server

IBRAMENU reaches a Linux server through a small agent that you install on it. The server appears
under **Linux servers** with its system, uptime, memory, disk and load.
**Services** on a server lists its systemd services, the failed ones first, and shows the latest log
lines of any of them. **Updates** lists the package updates that wait on it. The agent is tested on
Debian and Ubuntu, and needs systemd and `curl`.

1. Open **Linux servers** and press **Add a server**, beside the heading. (The form is already
   open while no server has been added yet.) Check the address and press **Show the command**. The address is how the Linux server reaches IBRAMENU, on port 8443.
2. Run the command on the Linux server, as root or as a user who may use `sudo`. The command uses
   `sudo` only where it is installed, so it also works in a container where you are root and
   `sudo` is missing. It works once, for 15 minutes.
3. The server appears in the list within a minute.

Its tile shows the memory, the load and every disk of the server itself: the one it starts from
as **Disk**, and others by where they are, such as **Disk at /var**. Network shares and the
storage that belongs to containers are left out. A disk that is 90% full is marked, and so is
one that has almost no room left for new files.

The command ends with what the server allows: `--system read-only --services read-only --docker
read-only`. Change a word to `off` before you run it, and IBRAMENU cannot even look at that part.
A log can hold what a service printed by mistake, such as a password. If that worries you for a
server, set its `services` to `off`.
`manage` allows changes: for `system`, installing updates that you approve and rebooting or shutting down the server, for `services`,
restarting a service, and for `docker`, starting, stopping and updating containers. Afterwards only root on that server can change it, and a change counts at once. See
[Change what a server allows](#change-what-a-server-allows).

### Install Docker with the agent

Tick **Also install Docker, ready for apps** before you copy the command. The command then ends
with `--docker manage --with-docker`: after the agent, it installs Docker Engine and the Compose
plugin from Docker's own package source, on Debian and Ubuntu, and lets IBRAMENU manage Docker on
that server, so that you can install apps on it from the [Apps](apps.md) page. A server that has
Docker already keeps it as it is. If Docker can't be installed, the agent stays installed and the
command says why.

A server that was added without Docker shows a command under **Docker** that installs it later.
It ends with `--only-docker` and does nothing else. To install apps from IBRAMENU afterwards, the
server must also allow it: `sudo /usr/local/lib/ibramenu-agent/ibramenu-agent allow docker=manage`.

How far both ways have been tried: [What is proven](proven.md#linux-servers).

A Linux server that is a virtual machine or container of a connected Proxmox server says so: "This
is VM 100 on Proxmox node pve1", and the guest's line on the Proxmox page links to its Linux server.
IBRAMENU knows the two as one machine by the hardware address of a network interface, which the
agent reports and Proxmox keeps in the guest's settings. A guest is recognised up to a minute after
its agent first called.

### Which guest a server is

The server's address is the server's own word. A server that someone took over could report a
neighbour's address, and a snapshot, a backup or a shutdown meant for it would land on the
neighbour's guest. So IBRAMENU remembers the link:

- The first time a server has an address of exactly one guest, and no other server is linked to
  that guest or claims it, IBRAMENU links the two by itself and notes it in the audit log.
- From then on only the remembered link counts. Whatever else the server reports changes nothing
  while it still has an address of its own guest.
- If it stops matching its guest and matches another one, or a new server matches a guest that is
  linked already, or the match was never clear, the server's tile asks **Which Proxmox guest is
  this?** and the Home page says that a server waits. Until an administrator answers, IBRAMENU
  does nothing to a guest for that server: no power buttons through Proxmox, and a
  [workflow](maintenance.md#workflows) leaves it out and says so in its report.
- **Yes, that's this server** links them, and takes the guest away from another server that had
  it. **No** is remembered, and IBRAMENU doesn't ask about the two again.

You see the question for good reasons too: after a guest was restored as a new guest, after its
network card was replaced, or when you added the same machine a second time. Say yes only to a
change that you made yourself. Under **Details** on the tile, an administrator can have IBRAMENU
**forget** what it remembers about the server and look again as for a new one. Removing a server
or a Proxmox connection forgets its links.

The first link is still the server's word, so a server that is compromised before it is ever
matched could claim a guest that no other managed server has. None of this has run on a real
Proxmox server yet.

## Reboot, shut down and start a server

A server's tile has a **Power** menu with **Reboot** and **Shut down**. Both ask first. When a
server needs a reboot to finish an update, a **Reboot now** button stands beside that message,
and the same line on the Home page has a **Reboot** link that opens the question. It needs the
operator or administrator role.

How IBRAMENU does it depends on the server:

- **A guest of a connected Proxmox server** is rebooted, shut down and started through Proxmox,
  if [actions are turned on](proxmox.md) for that Proxmox server. This also works while the
  server's agent is offline, a server that is shut down has **Start** on its tile, and it is
  listed under the guest's latest actions on the Proxmox page. Stop, which is like pulling the
  power cord, stays on the Proxmox page.
- **Any other server**, such as a physical machine, is asked through its agent. That needs
  `system` set to `manage` on the server and a connected agent. The server goes down a few
  seconds after it answers. IBRAMENU can't start it again after a shutdown, and the question
  says so. The agent won't do it while the package manager is in use, and an agent from before
  this version must be updated first.

While IBRAMENU is installing updates on a server, it won't shut the server down or reboot it,
through Proxmox or through the agent, and the Proxmox page refuses Shut down, Restart, Stop and
a stop-mode backup for that guest: a package manager that is cut off halfway can leave a server
that no longer installs anything. Wait for the install to finish. If it really can't wait, do
it in Proxmox itself.

If IBRAMENU itself appears to run on the server, the question says so: a reboot takes IBRAMENU
offline until the server is back. IBRAMENU can't always tell, so don't rely on the warning.

## Install updates and restart a service

A server that was added with the command as shown only lets IBRAMENU read. To let it change
things, see [Change what a server allows](#change-what-a-server-allows).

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
- A change is sent to a server once, and never again. The agent names the changes it is working
  on each time it calls. A change that it no longer names, because the agent or the server was
  restarted meanwhile or the hand-over got lost, is shown as "Outcome unknown" about a minute
  later, and the server is free for the next one. Check on the server what happened. An agent
  from before this version doesn't name its changes, and there the wait is still 70 minutes.
- Updates are installed outside the agent's own service, so restarting, replacing or stopping
  the agent doesn't stop the package manager halfway. If an install was interrupted all the
  same, by a power cut or a reboot, the package manager refuses every install until that one is
  finished. **Updates** then says so and shows **Finish the interrupted install**. It runs
  `dpkg --configure -a` and then `apt-get install --fix-broken`, which set up what was already
  unpacked. It removes nothing and brings no newer versions.
- One request installs up to about 1,000 updates. With more than that, which happens on a server
  that was not patched for a long time, IBRAMENU says so at once: untick some, install about 500
  at a time, then come back for the rest. A patch run stops at such a server with the same words.
- IBRAMENU does not restart the server. It says when an installed update needs a restart.

## Change what a server allows

Each server has three limits, for its `system`, its `services` and `docker`, and each is `off`,
`read-only` or `manage`. Only root on that server can change them. Nothing that IBRAMENU sends
can. Run this on the server, and name only what you want to change:

```bash
sudo /usr/local/lib/ibramenu-agent/ibramenu-agent allow system=manage services=manage
```

It checks what you typed before it writes anything, prints the new limits, and IBRAMENU shows
them within a minute. Nothing needs a restart. `sudo /usr/local/lib/ibramenu-agent/ibramenu-agent status` shows the limits again.

Two more settings are for apps from the catalogue: `app-access=docker-socket,host-network` is
the extra access that apps may have, and `app-folders=/mnt,/srv` the folders they may use.
`app-access+=host-network` adds to a list instead of replacing it.

The limits are kept in `/etc/ibramenu-agent/policy.json`. You can still edit that file by hand,
but one missing comma makes the agent refuse everything. IBRAMENU then shows "This server's
policy file can't be used" on the server's tile, with the reason. Mend the file, or write a new
one:

```bash
sudo /usr/local/lib/ibramenu-agent/ibramenu-agent allow --replace system=read-only services=read-only docker=read-only
```

An agent from before 3.0.0-preview.3 doesn't know `allow`. Edit the file there, for example
`{"system": "manage", "services": "manage", "docker": "off"}`, and update the agent.

## If IBRAMENU's address changes

An agent remembers the address it was added with. If IBRAMENU moves, to a new IP address or
another name, tell each server where it is now, as root:

```bash
sudo /usr/local/lib/ibramenu-agent/ibramenu-agent server https://NEW-ADDRESS:8443
```

The command first checks that IBRAMENU answers at the new address with the key that this server
has trusted since it was added. If it doesn't, nothing is changed. Then it saves the address and
restarts the agent. The server stays in the list with its history, its limits and its apps. It
can't be used to hand a server to another IBRAMENU: the key stays the same. Add `--force` to
save an address where IBRAMENU isn't running yet.

## A clone or a restored copy of a server

A server is known to IBRAMENU by the key of its agent. A clone of a guest, a template with the
agent inside, or a backup restored beside the original starts with the same key, so two machines
call in as one server, and a change could land on either of them.

IBRAMENU notices this within about a minute: the server's tile says "Two machines are using this
server's key", and no change is sent to either until it is sorted out. Give the copy its own
identity. On the copy, as root:

```bash
sudo /usr/local/lib/ibramenu-agent/ibramenu-agent uninstall
```

Then add it with **Add a server** like any new one. The note clears a few minutes later. Apps
and containers on the copy are not touched, and the original keeps its entry and its history.
An agent from before this version is not noticed this way.

## Update the agent

When IBRAMENU has a newer, signed version of the agent than a server runs, the server's card says
so, and so does a line on Home. Agents never update by themselves: you press a button.

- **Update all agents**, at the top of the Linux servers page, updates one server at a time and
  waits until each one is connected again with the new version. If one fails, it stops there and
  leaves the servers after it alone. **Stop after this server** does the same on request.
- **Update agent** on a server's card updates only that server.

Both need the server's `system` limit at `manage`. Servers that can't be updated from here are listed
as skipped, each with the reason: offline, system access not set to `manage`, or an agent from a
build of the code. Only an administrator sees the buttons. Updates of several agents and patch
runs don't run at the same time.

For each server:

1. The agent fetches the new program and its signature from IBRAMENU.
2. It checks the signature against the project's release key, which is built into every agent, and
   that the version is newer than its own. A program that the project did not sign, one that was
   changed, or an older version is refused. IBRAMENU itself cannot get around this.
3. The running agent starts the new version on trial and watches it. If the new version reaches
   IBRAMENU within three minutes, it takes over. If it stops or stays silent, it is deleted, the
   old agent carries on, and the server's card says that the update was undone and why.

The old program is kept as `ibramenu-agent.old` beside the new one. If IBRAMENU restarts while
several agents are being updated, the one in progress still finishes and the rest are not
started: press the button again.

### Replace an agent by hand

An agent from a build of the code (its version ends in `-dev`) never accepts a release: a
preview counts as older than it. A server whose system is not set to `manage` can't be asked
either. Replace the agent once on such a server, as root:

<!-- replace-agent -->
```bash
dir=/usr/local/lib/ibramenu-agent
server=$(sed -n 's/.*"url":"\([^"]*\)".*/\1/p' /var/lib/ibramenu-agent/server.json)
pin=$(sed -n 's/.*"pin":"\([^"]*\)".*/\1/p' /var/lib/ibramenu-agent/server.json)
curl -fsSk --proto '=https' --pinnedpubkey "$pin" -o "$dir/ibramenu-agent.download" \
  "$server/agent/v1/agent/$(dpkg --print-architecture)" \
  && chmod 755 "$dir/ibramenu-agent.download" && "$dir/ibramenu-agent.download" version \
  && mv -f "$dir/ibramenu-agent.download" "$dir/ibramenu-agent" \
  && systemctl restart ibramenu-agent
```
<!-- /replace-agent -->

It downloads the agent that this IBRAMENU hands out, checking IBRAMENU's key the way the install
command does, prints its version and restarts the service. The server stays in the list with its
access settings, and apps and containers are not touched. The Linux servers page shows the same
command under **Replace an agent by hand**. After that, updates come through the buttons.

Removing the server and adding it again also works: run
`/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` on it, remove it in IBRAMENU, then use
**Add a server**. See "Release key" below.

## Patch several servers in a row

Under **Patch several servers**, **Plan a patch run** asks every connected server that allows
`manage` for its system which updates wait. Untick the servers you want to leave out and start the
run. It then goes through the servers in the order of the list, one at a time:

1. Before the updates it checks that the agent answers, that at least 500 MB are free on the
   disk and that no other program is using the package manager, and notes which services have
   already failed and which containers run.
2. It installs exactly the versions that the server listed when you planned the run.
3. Fifteen seconds later it checks the server's health: the agent answers, no service has
   failed that had not failed before, and every container that ran before runs again and isn't
   unhealthy. A server gets two minutes for that, because containers take a while to come back
   after an update of Docker. A container that Docker has had to start again since counts as
   not running well, because one that keeps failing looks fine between two tries.

At the first server that fails a step, the run stops. The servers after it are not touched, and the
run says where it stopped and why. Nothing is rolled back on the server that failed: look at it,
and plan a new run for the rest. **Stop after this server** lets the current server finish and
leaves the others alone. One patch run goes at a time, and it carries on after a restart of
IBRAMENU. A server that keeps its services to itself (`"services": "off"`) is patched without the
check of its services, and the run says so. The same goes for its containers with
`"docker": "off"`, and for a server without Docker. A container that was stopped, restarting or
unhealthy before the updates is not asked for afterwards, and one that crashes again and again
can look fine at the moment of the check. Put a server that matters less first.

After IBRAMENU starts, for example after an update of IBRAMENU or a reboot of its machine, its
servers need a moment to find it again: usually seconds, at most about five minutes. Until a
server has called in, a patch run, an app install or an update of the agents waits for it
instead of calling it offline, and scheduled checks, patch windows and workflows start once
every server is back or that time has passed. A server that is still away after that is
reported as before.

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
