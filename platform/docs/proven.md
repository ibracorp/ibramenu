# What is proven

<!-- This page is written from proof.yaml by "go test ./docs -run Proven -update". Change that file, not this page. -->

IBRAMENU changes real servers, so this page says plainly how far each feature has been tried.
It is the only place in the guide that does. Of the 72 features below, **17 are proven on the
newest release, 3.0.0-preview.3**, and 25 more were proven on an older one and not tried again since.

- **Checked with every change** is what runs by itself before anything is merged. "Tests with
  stand-ins" means that Proxmox, Docker or the outside service was played by a program of the
  project's own. Every real-server fault so far was something a stand-in did not know, which is
  why that column alone proves nothing here.
- **On real machines** is what a person did on real hardware, and said. So far that is one
  server with Proxmox VE 9, its guests, and phones. "Gone through" means that a test was done
  and nothing was reported: that is not counted as a pass.
- **Proven** is "Yes" when it worked on real machines on the newest release, or when the checks
  run it against a real Proxmox VE. "On" with a version means that it worked there once and
  has not been tried since. Anything else is "No", however many tests it has.

A "No" does not mean that it is broken. It means: try it first on a guest or a server that does
not matter. [What it does not do yet](limits.md) lists what is missing altogether. Did you try
something from this page? [Tell us](troubleshooting.md#report-a-problem), with the version at the
foot of the page: that is how a row changes.

## Proxmox

| Feature | Checked with every change | On real machines | Proven |
|---|---|---|---|
| [Connect a Proxmox server with one command](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Overview of nodes, guests, storage and backup jobs, and what needs attention](proxmox.md) | Real browser engines, tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Start, shut down, restart and stop a guest](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. Restart, from a phone. Shut down was refused while updates were being installed, as it should be. | **Yes** |
| [Take, roll back to and delete a snapshot](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Back up a guest](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Restore a backup as a new guest](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Resize a guest](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. On an Ubuntu container. The line that says what the guest has afterwards was added after that and has not been looked at there. | On 3.0.0-preview.2 |
| [Download a container template](create.md) | Tests with stand-ins | A fault was found on 3.0.0-preview.2, 1 January 2027 and fixed. The fix has not been tried there. A template for another kind of processor was offered, and one that is neither Debian nor Ubuntu could be set up. | No |
| [Tags, and links into the Proxmox web interface](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Pending updates of Proxmox itself](proxmox.md#pending-updates-of-proxmox-itself) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [A backup job that is turned off is shown as no cover](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [Stop a backup, a restore, a template download or a create run](proxmox.md#stop-a-backup-a-restore-or-a-download) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. A backup and a create run were stopped. A restore and a template download were not. | **Yes** |
| [Confirm a server's changed certificate](proxmox.md#when-a-servers-certificate-changes) | Tests with stand-ins | Not tried. | No |
| [The warning for a node that can't check for updates, and "Last backup" read from each node's history](proxmox.md) | Tests with stand-ins | Not tried. | No |
| [The guest that IBRAMENU itself runs in is marked and protected](proxmox.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [Alert for a guest that stopped by itself](alerts.md) | Tests with stand-ins | Not tried. | No |
| [Proxmox Backup Server page](backup-server.md) | Tests with stand-ins | Not tried. The stand-in is built from Proxmox Backup Server's published API. | No |
| [Clusters, and a node that is off](proxmox.md) | Tests with stand-ins | Not tried. | No |

## Create

| Feature | Checked with every change | On real machines | Proven |
|---|---|---|---|
| [A container or a virtual machine from a template, set up as a managed server](create.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. A container. | **Yes** |
| [A console password for a new container](create.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [The QEMU guest agent tick box, with the agent installed during setup](create.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [A new virtual machine keeps its template's firewall and VLAN settings, and a restored copy does not start at boot](create.md) | Tests with stand-ins | Not tried. | No |
| [A new virtual machine with Docker and a bundle of apps](create.md#install-apps-on-the-new-server) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |

## Linux servers

| Feature | Checked with every change | On real machines | Proven |
|---|---|---|---|
| [Add a server, and see its system, services and logs](linux-servers.md) | Real Docker, real systemd, tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Install updates, and patch runs that stop at a failed health check](linux-servers.md) | Real Docker, tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. A patch run of two servers carried on after IBRAMENU was restarted in the middle of it. No check failed. | **Yes** |
| [Reboot a server that is a Proxmox guest, from Home](linux-servers.md#reboot-shut-down-and-start-a-server) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Reboot or shut down through the agent, on a server that is not a Proxmox guest](linux-servers.md#reboot-shut-down-and-start-a-server) | Tests with stand-ins | Not tried. | No |
| [The link between a server and its Proxmox guest is remembered, and a change is asked about](linux-servers.md#which-guest-a-server-is) | Tests with stand-ins | Not tried. | No |
| [A patch run looks at the server's containers before and after](linux-servers.md) | Tests with stand-ins | Not tried. | No |
| [A change that got lost ends after a minute](linux-servers.md#install-updates-and-restart-a-service) | Tests with stand-ins | Not tried. | No |
| [Two machines with one server's key are noticed, and changes wait](linux-servers.md#a-clone-or-a-restored-copy-of-a-server) | Tests with stand-ins | Not tried. | No |
| [Updates are installed outside the agent's service, and an interrupted install can be finished](linux-servers.md#install-updates-and-restart-a-service) | Real Docker, real systemd, tests with stand-ins | Not tried. With every pull request, an interrupted install is finished with the real package manager of Ubuntu under real systemd. | No |
| [The commands that change what a server allows and where IBRAMENU is](linux-servers.md#change-what-a-server-allows) | Real Docker, real systemd, tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. The command that changes what a server allows. The one that says where IBRAMENU is was not tried. | **Yes** |
| [Every disk of a server is shown and watched](linux-servers.md) | Tests with stand-ins | Not tried. | No |
| [Update all agents](linux-servers.md#update-the-agent) | Real Docker, tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. From the agents of 3.0.0-preview.2, with the signatures of this release. | **Yes** |
| [Replace an agent by hand](linux-servers.md#replace-an-agent-by-hand) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Add a server with Docker installed by the same command](linux-servers.md) | Tests with stand-ins | Not tried. | No |

## Docker and apps

| Feature | Checked with every change | On real machines | Proven |
|---|---|---|---|
| [Compose projects, containers, logs, images, networks and volumes](docker.md) | Tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Start, stop, restart and update containers](docker.md) | Tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [An update of a project's images fails when a container doesn't come up](docker.md) | Tests with stand-ins | Not tried. | No |
| [Remove unused images](docker.md#remove-unused-images) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [Install, change and remove an app from the catalogue](apps.md) | Real Docker, tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. Installed and updated. Nothing was removed. | **Yes** |
| [Take over an app that IBRAMENU 2 installed](moving-from-2.md) | Real Docker, tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Undo an app update](apps.md) | Real Docker, tests with stand-ins | Not tried. With every pull request, a real app is updated and the update undone with real Docker. | No |
| [Install several apps at once, with one that fails](apps.md#install-several-apps-at-once) | Tests with stand-ins | Not tried. | No |
| [The warning before an app is installed on a public address](apps.md#who-can-reach-an-app) | Tests with stand-ins | Not tried. | No |
| [Keep an app to one address of its server](apps.md#keep-an-app-to-one-address) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. Only the server itself. | **Yes** |
| [Traefik, SWAG and Cloudflare Tunnel with a real domain](apps.md) | Tests with stand-ins | Not tried. | No |

## Maintenance and alerts

| Feature | Checked with every change | On real machines | Proven |
|---|---|---|---|
| [Scheduled checks with a report](maintenance.md) | Real Docker, tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [Patch windows](maintenance.md) | Real Docker, tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [A workflow that backs up, updates the system and the apps, and checks](maintenance.md#workflows) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [App updates on a schedule, alone](maintenance.md#app-updates-on-a-schedule) | Tests with stand-ins | Not tried. | No |
| [An alert when an app stops working](alerts.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [An alert for a run that hangs](maintenance.md#when-a-run-hangs) | Tests with stand-ins | Not tried. | No |
| [Alerts that arrive on a phone](alerts.md) | Tests with stand-ins | Worked on 3.0.0-preview.3, 2 January 2027. The alert for an app that stopped. | **Yes** |
| [Each kind of alert against its real service (Discord, email, ntfy, Telegram, a webhook)](alerts.md) | Tests with stand-ins | Not tried. | No |

## IBRAMENU itself

| Feature | Checked with every change | On real machines | Proven |
|---|---|---|---|
| [Install from the image with Docker](install.md) | Real Docker | Worked on 3.0.0-preview.3, 2 January 2027. | **Yes** |
| [Install without Docker, with the script](install.md#without-docker) | Real systemd | Not tried. | No |
| [Install on a Proxmox node with one command](install.md#on-proxmox-with-one-command) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Update from the release before, and go back](update.md) | Real Docker | Worked on 3.0.0-preview.3, 2 January 2027. The update, with the image of this release before it was published. Going back was not tried. | **Yes** |
| [HTTPS with the certificate that IBRAMENU makes](https.md) | Real Docker, tests with stand-ins | Not tried. | No |
| [Sign-in with two-factor codes](people.md) | Tests with stand-ins | Worked on 3.0.0-preview.1, 28 December 2026. | On 3.0.0-preview.1 |
| [People with roles](people.md#people-and-roles) | Tests with stand-ins | Not tried. | No |
| [Back up IBRAMENU to its backup folder](backup.md) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. With Back up now. A backup at its scheduled time was not waited for. | On 3.0.0-preview.2 |
| [Back up IBRAMENU on a schedule, read back and tried again the same day](backup.md#scheduled-backups) | Tests with stand-ins | Not tried. | No |
| [Restore IBRAMENU from a backup](backup.md) | Tests with stand-ins | Not tried. | No |
| [Home, with what needs attention](first-setup.md) | Real browser engines, tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Install to a phone's home screen](first-setup.md#install-it-on-your-phone) | Real browser engines | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [Reach IBRAMENU away from home](away-from-home.md) | Nothing | Not tried. | No |
| [The diagnostics file holds nothing private](troubleshooting.md#the-diagnostics-file) | Tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. | On 3.0.0-preview.2 |
| [The public demo](public-demo.md) | Real Docker, real browser engines, tests with stand-ins | Worked on 3.0.0-preview.2, 1 January 2027. It is online. | On 3.0.0-preview.2 |
| [ARM servers](install.md) | Tests with stand-ins | Not tried. The programs are built for ARM with every pull request, and not run there. | No |
