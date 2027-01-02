# What it does not do yet

- It cannot restore a backup over a guest that exists, restore a backup of a guest that is no
  longer there, or restore a privileged container (Proxmox keeps that for root). It cannot delete
  backups or change backup jobs. That comes in later milestones.
- Resizing a guest has only run in the tests so far, not on a real server. It changes CPU cores,
  memory and the disk the guest starts from, nothing else: not other disks, the network, or a
  virtual machine with more than one CPU socket. It can't make a disk smaller, and it doesn't
  grow the partition or file system inside a virtual machine.
- Tags and the links into the Proxmox web interface have only run in the tests so far, not on a
  real server. IBRAMENU can't change a guest's tags.
- Restoring a backup as a new guest has only run in the tests so far, not on a real server.
- **IBRAMENU supports Proxmox VE 9.** Proxmox VE 8 reached its end of life in August 2026 and is
  not tested: it may work, but problems that only show on VE 8 will not be fixed.
- Everything on these pages has had one full test on a real server: one node with Proxmox VE 9.
  That is one server, so try a new kind of action on a guest or a server that does not matter
  first. Clusters, a node that is off and ARM servers have only run in the tests.
- Downloading a container template has only run in the tests so far, not on a real server. It
  offers Proxmox's own list only, not a file from another address, and it can't remove a template.
- When it creates a guest, it does not make templates for virtual
  machines (the page shows the commands), sets no password (SSH key only; `pct enter` for a
  container), one network card, IPv4 only, and no pools. Apps are added afterwards, on the Apps
  page. Create runs are not on the Activity page yet, but they are in the audit log.
- On Linux servers it installs updates, alone or as a patch run over several servers, restarts
  services, and [reboots or shuts down a server](linux-servers.md#reboot-shut-down-and-start-a-server).
  It cannot yet start or stop a service, and it never reboots a server by itself, also not on a
  schedule or after updates. Rebooting, shutting down and starting a server from its tile have
  only run in the tests and the demo, not on a real server.
  A patch window takes no snapshot in Proxmox before it starts, but a [workflow](maintenance.md#workflows) does.
  A workflow's steps are fixed (snapshot or backup, updates, app updates, check): it cannot yet
  reboot a server, it never deletes a backup, and it never rolls back or undoes an app update by itself.
  [App updates on a schedule](maintenance.md#app-updates-on-a-schedule) have not been tried on a real server yet. A patch run always follows the order of the list.
- The remembered link between a Linux server and its Proxmox guest, its question to an
  administrator, and the look at the containers around a patch run have only run in the tests,
  not on a real server. [Which guest a server is](linux-servers.md#which-guest-a-server-is)
- An agent that was installed from a build of the code made before 28 December 2026 has no
  release key built in and never updates itself. Run `uninstall` on that server and add it again.
- These need the agent of this version, and none of them has run on a real server yet, only in
  the tests: a change that got lost ends after a minute, two machines with one key are noticed,
  updates are installed outside the agent's service, **Finish the interrupted install**, and
  the commands `ibramenu-agent allow` and `ibramenu-agent server`. "Finish the interrupted
  install" and the two commands did run with the real package manager on Ubuntu 24.04 in the
  checks. On a server without systemd the package manager still runs inside the agent.
- **Remove unused images** removes images only. Stopped containers, unused volumes, networks
  and Docker's build cache stay, so a disk that those fill is not freed from IBRAMENU.
- After an update of a project's images IBRAMENU looks at its containers once, 20 seconds
  later. A container that fails later than that is not noticed, and nothing is rolled back:
  the project keeps the new images.
- **Update all agents** has only run against stand-in agents, not yet against real servers. Its
  progress is kept in memory: after a restart of IBRAMENU the servers that were not reached yet
  are not started, and the panel is gone.
- Going back after a failed update of an app has only run against a stand-in for Docker.
  Traefik, SWAG and Cloudflare Tunnel have not run with a real domain.
  An app whose record on the server was lost cannot be attached again from the web interface, and
  an app's storage folders cannot be moved from there.
- Updates work with `apt`, so on Debian, Ubuntu and their relatives.
- Alerts go to Discord, email, ntfy, Telegram and a webhook. None of them has been tried against
  the real service yet: Discord, a real mail provider, ntfy.sh, Telegram, Home Assistant, Gotify
  and Slack have only run against stand-ins in the tests, so use Send a test after adding one.
  A webhook sends one fixed JSON body: you can't shape it or add headers. ntfy and webhooks
  don't go through an outgoing proxy. The alert for a guest that stopped by itself needs the list of recent tasks from Proxmox to
  tell it from a guest that someone stopped: if the token can't read it, nothing is sent. It
  has only run against a stand-in, so a real crash, a real shutdown from inside a guest and
  high-availability moves are untested. A disk alert covers the disks of a Linux server
  itself and Proxmox storage, not network shares or a Proxmox node's own disk. The alert for an
  app that stops working covers apps from the catalogue, not other containers, and asks the
  app on its own server: it doesn't tell you that the app can't be reached from outside. The certificate alert is
  for IBRAMENU's own HTTPS certificate, not for the certificates of your Proxmox servers or apps.
- Two things about Proxmox have only run against a stand-in: a backup job that is turned off
  shown as "Backup job is off", and the mark, warnings and refusals for the guest that IBRAMENU
  itself runs in. IBRAMENU can't recognise its own guest when it runs in Docker with a network
  of its own inside a guest whose agent isn't added.
- Scheduled backups of IBRAMENU itself go to a folder on its own machine, or to a disk or share
  mounted there. It does not send them anywhere by itself (no upload to cloud storage, no
  email), and scheduled backups have only run in the tests so far, not on a real server.
- The Backup Server page has only run against a stand-in built from Proxmox Backup Server's
  published API, not against a real backup server yet. It shows nothing about tape, sync jobs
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
- Installing several apps at once, choosing apps while creating a server, and installing Docker
  with the command that adds a server are not yet tried on a real server. Apps in a set get
  their default settings only, and an app that needs a setting from you or special access is
  installed on its own.
- [Installing IBRAMENU on a phone](first-setup.md#install-it-on-your-phone) has not been tried on a
  real iPhone or Android phone yet, and neither have the two set-ups in
  [Reach IBRAMENU away from home](away-from-home.md). Every page is checked automatically in the
  engines of Chrome, Firefox and Safari, on computers that stand in for them. The installed app
  does not work without a connection, and it has no button to reload a page.
- [Installing on Proxmox with one command](install.md#on-proxmox-with-one-command) has not been
  tried on a real Proxmox node yet, only against stand-ins for Proxmox's commands. It needs a
  release with a package, so it works from `3.0.0-preview.2` on. It is made for Proxmox VE 9
  and one node's own storage and network: no VLAN, no IPv6 address, no arm64.
- [Pending updates of Proxmox itself](proxmox.md#pending-updates-of-proxmox-itself) have only run
  in the tests so far, not against a real node. IBRAMENU shows them and can't install them, it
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
