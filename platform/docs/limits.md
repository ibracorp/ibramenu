# What it does not do yet

This page lists what is missing. How far each feature that is there has been tried, in the
checks and on real machines, is on one page: [What is proven](proven.md).

- It cannot restore a backup over a guest that exists, restore a backup of a guest that is no
  longer there, or restore a privileged container (Proxmox keeps that for root). It cannot delete
  backups or change backup jobs. That comes in later milestones.
- Resizing a guest changes CPU cores,
  memory and the disk the guest starts from, nothing else: not other disks, the network, or a
  virtual machine with more than one CPU socket. It can't make a disk smaller, and it doesn't
  grow the partition or file system inside a virtual machine.
- IBRAMENU shows a guest's tags and can't change them.
- **IBRAMENU supports Proxmox VE 9.** Proxmox VE 8 reached its end of life in August 2026 and is
  not tested: it may work, but problems that only show on VE 8 will not be fixed.
- Real machines so far are one node with Proxmox VE 9 and its guests. That is one server, so try
  a new kind of action on a guest or a server that does not matter first, and look at
  [What is proven](proven.md) for clusters, a node that is off and ARM servers.
- Downloading a container template offers Proxmox's own list only, not a file from another address, and it can't remove a template.
- When it creates a guest, it does not make templates for virtual
  machines (the page shows the commands), one network card, IPv4 only, and no pools. A password
  is only set if you enter a console password. Apps are added afterwards, on the Apps
  page. Create runs are not on the Activity page yet, but they are in the audit log.
- On Linux servers it installs updates, alone or as a patch run over several servers, restarts
  services, and [reboots or shuts down a server](linux-servers.md#reboot-shut-down-and-start-a-server).
  It cannot yet start or stop a service, and it never reboots a server by itself, also not on a
  schedule or after updates.
  A patch window takes no snapshot in Proxmox before it starts, but a [workflow](maintenance.md#workflows) does.
  A workflow's steps are fixed (snapshot or backup, updates, app updates, check): it cannot yet
  reboot a server, it never deletes a backup, and it never rolls back or undoes an app update by itself.
  A patch run always follows the order of the list.
- An agent that was installed from a build of the code made before 28 December 2026 has no
  release key built in and never updates itself. Run `uninstall` on that server and add it again.
- On a server without systemd the package manager still runs inside the agent, so a restart
  of the agent can still interrupt an install there.
- **Remove unused images** removes images only. Stopped containers, unused volumes, networks
  and Docker's build cache stay, so a disk that those fill is not freed from IBRAMENU.
- After an update of a project's images IBRAMENU looks at its containers once, 20 seconds
  later. A container that fails later than that is not noticed, and nothing is rolled back:
  the project keeps the new images.
- The progress of **Update all agents** is kept in memory: after a restart of IBRAMENU the servers that were not reached yet
  are not started, and the panel is gone.
- Traefik, SWAG and Cloudflare Tunnel have not run with a real domain.
  An app whose record on the server was lost cannot be attached again from the web interface, and
  an app's storage folders cannot be moved from there.
- Updates work with `apt`, so on Debian, Ubuntu and their relatives.
- Alerts go to Discord, email, ntfy, Telegram and a webhook. The checks play those services
  themselves (Discord, a mail provider, ntfy.sh, Telegram, Home Assistant, Gotify and Slack), so
  use Send a test after adding one.
  A webhook sends one fixed JSON body: you can't shape it or add headers. ntfy and webhooks
  don't go through an outgoing proxy. The alert for a guest that stopped by itself needs the list of recent tasks from Proxmox to
  tell it from a guest that someone stopped: if the token can't read it, nothing is sent. A real
  crash, a real shutdown from inside a guest and high-availability moves are untested. A disk alert covers the disks of a Linux server
  itself and Proxmox storage, not network shares or a Proxmox node's own disk. The alert for an
  app that stops working covers apps from the catalogue, not other containers, and asks the
  app on its own server: it doesn't tell you that the app can't be reached from outside. The certificate alert is
  for IBRAMENU's own HTTPS certificate, not for the certificates of your Proxmox servers or apps.
- IBRAMENU can't recognise its own guest when it runs in Docker with a network
  of its own inside a guest whose agent isn't added.
- Scheduled backups of IBRAMENU itself go to a folder on its own machine, or to a disk or share
  mounted there. It does not send them anywhere by itself (no upload to cloud storage, no
  email). Reading
  a backup back proves the file at that moment: it can't tell when a disk loses it later, or
  when a network share answers from its memory and not from the disk. There is no button yet to
  check an older backup or to test a password you typed.
- A run that hangs is reported and never ended by IBRAMENU, and there is no button to end one.
- The Backup Server page shows nothing about tape, sync jobs
  (apart from ones that failed) or remotes, and it is not part of the scheduled check or the
  alerts yet.
- No single sign-on, no passkeys or security keys. The three [roles](people.md#people-and-roles) are fixed:
  there are no roles of your own, and a role counts for every server, not for some of them.
- The usage graphs go back seven days, not further. They show no network or disk activity, no
  disk of a guest, and for a Linux server the load, not the processor use.
- IBRAMENU does not fetch a certificate from Let's Encrypt by itself. Without your own certificate,
  browsers warn once about the one it made.
- Behind a reverse proxy, everyone shares one address, so one person's wrong sign-in attempts make
  others wait too, unless `IBRAMENU_TRUSTED_PROXIES` names the proxy.
- An app's port is opened on every address of its server unless you choose one on its form.
  Several apps installed in one go, and the apps of a new server, always start on every
  address. The warning before an install goes by one IPv4 address of the server: it doesn't see
  IPv6 addresses, a router that forwards a port, or a firewall in front of the server.
  [Who can reach an app](apps.md#who-can-reach-an-app)
- Apps in a set get their default settings only, and an app that needs a setting from you or special access is
  installed on its own.
- Every page is checked automatically in the engines of Chrome, Firefox and Safari, on computers
  that stand in for phones. [Installed on a phone](first-setup.md#install-it-on-your-phone), the app
  does not work without a connection, and it has no button to reload a page.
- [Installing on Proxmox with one command](install.md#on-proxmox-with-one-command) needs a
  release with a package, so it works from `3.0.0-preview.2` on. It is made for Proxmox VE 9
  and one node's own storage and network: no VLAN, no IPv6 address, no arm64.
- Whether root can sign in over SSH with a container's console password depends on the template
  and was not checked template by template.
- IBRAMENU shows [pending updates of Proxmox itself](proxmox.md#pending-updates-of-proxmox-itself)
  and can't install them, it
  can't tell which of them are security updates, and on Proxmox VE older than 9.2.31 it can't see
  them at all.
- The [public demo](public-demo.md) has run on test machines and in a real browser, not yet on
  the internet behind a tunnel, and its Compose file has not run with a real Docker.
- The [search](first-setup.md#search-everything) finds things by name, place and state. It does
  not look inside logs, the Activity page or backups, and the only changes it can ask for are
  reboot, restart and shut down. The Activity page and the backup lists don't sort by column.

- The [diagnostics file](troubleshooting.md#the-diagnostics-file) holds versions, counts and
  states. It has no log lines and no error messages, so for some problems we will still ask
  for those.

Found a problem? [When something goes wrong](troubleshooting.md#when-something-goes-wrong) lists
the common ones, and says how to [report a problem](troubleshooting.md#report-a-problem). For a
security problem, please use [private reporting](https://github.com/ibracorp/ibramenu/security/advisories/new)
instead.
