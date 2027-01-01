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

The command ends with what the server allows: `--system read-only --services read-only --docker
read-only`. Change a word to `off` before you run it, and IBRAMENU cannot even look at that part.
A log can hold what a service printed by mistake, such as a password. If that worries you for a
server, set its `services` to `off`.
`manage` allows changes: for `system`, installing updates that you approve and rebooting or shutting down the server, for `services`,
restarting a service, and for `docker`, starting, stopping and updating containers. Afterwards only root on that server can change it, in
`/etc/ibramenu-agent/policy.json`, and a change counts at once. `ibramenu-agent status` shows it.

### Install Docker with the agent

Tick **Also install Docker, ready for apps** before you copy the command. The command then ends
with `--docker manage --with-docker`: after the agent, it installs Docker Engine and the Compose
plugin from Docker's own package source, on Debian and Ubuntu, and lets IBRAMENU manage Docker on
that server, so that you can install apps on it from the [Apps](apps.md) page. A server that has
Docker already keeps it as it is. If Docker can't be installed, the agent stays installed and the
command says why.

A server that was added without Docker shows a command under **Docker** that installs it later.
It ends with `--only-docker` and does nothing else. To install apps from IBRAMENU afterwards, the
server's `/etc/ibramenu-agent/policy.json` must also say `"docker": "manage"`.

Both ways are not yet tried on a real server.

A Linux server that is a virtual machine or container of a connected Proxmox server says so: "This
is VM 100 on Proxmox node pve1", and the guest's line on the Proxmox page links to its Linux server.
IBRAMENU knows the two as one machine by the hardware address of a network interface, which the
agent reports and Proxmox keeps in the guest's settings. Nothing is set up or saved for it. A guest
is recognised up to a minute after its agent first called, and an agent from before this version
must be updated first.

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

If IBRAMENU itself appears to run on the server, the question says so: a reboot takes IBRAMENU
offline until the server is back. IBRAMENU can't always tell, so don't rely on the warning.

## Install updates and restart a service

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

## Update the agent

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

## Patch several servers in a row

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
