# IBRAMENU 3.0 early preview

Thank you for trying IBRAMENU 3.0 early. It is the web platform that will follow the Bash menu:
one page for your Proxmox VE servers, Linux servers, Docker and apps. A preview is for finding
problems, so please expect some, and tell us about them.

IBRAMENU 2.x is not affected. It keeps working, gets no update notice from this, and can run
beside 3.0.

## Before you start

- **Use it on things you can afford to lose.** Start with a test guest, a spare server or a
  snapshot. IBRAMENU can stop guests, delete snapshots, install updates and remove apps, and real
  machines so far are one Proxmox server and its guests: [What is proven](docs/proven.md).
- **Keep it on a network you trust, and never on the internet.** Use it on your own network, over
  a VPN such as Tailscale or WireGuard, or behind a reverse proxy. From 3.0.0-preview.2 the web
  interface encrypts itself with HTTPS, so nobody on the network can read your password or change
  the install commands that the page shows. 3.0.0-preview.1 has no HTTPS of its own.
- **Give it only the rights you want it to use.** It starts read-only everywhere. When you
  connect a Proxmox server, you tick what IBRAMENU may do there (see everything, control guests,
  create guests), and you can limit control to certain guests. Each Linux server allows more
  only when you say so on that server.
- **Turn on two-factor codes** on the Account page once you are in. A sign-in lasts seven days,
  and only actions that cannot be undone ask for the password again, so sign out on a computer
  that others use.
- **Back up its data** before every update: [how](docs/backup.md). The data folder
  holds the database and the key that protects the saved Proxmox tokens, so a copy of it, or a
  backup, is worth as much as those tokens. Keep it as safe as a password.

## Install

You need a machine that can reach your Proxmox servers, such as a small VM or container. It
needs about 35 MB of memory, and runs on Intel/AMD and ARM. With Docker, it runs without root and
with a read-only system:

```bash
mkdir ibramenu && cd ibramenu
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/release/compose.yaml
docker compose up -d
docker compose logs ibramenu    # shows the setup code
```

No Docker? From the second preview on, one script installs IBRAMENU as a service on Debian or
Ubuntu: see [Install](docs/install.md#without-docker). Coming from the Bash menu? See
[Moving from IBRAMENU 2](docs/moving-from-2.md).

Open `https://<address of the machine>:8090`. The first time, your browser warns about the
certificate that IBRAMENU made for itself: choose **Advanced** and continue
([why, and how to check it](docs/https.md#https)). With 3.0.0-preview.1, open `http://` instead.
Enter the setup code, and choose a name and a
password. To connect a Proxmox server, tick what IBRAMENU may do, paste the command that the
page shows into the shell of your Proxmox node, and paste the code it prints back into the page.
The [guide](docs/first-setup.md) has the details.

The foot of every page shows the version, such as `IBRAMENU 3.0.0-preview.1`.

## Update

```bash
cd ibramenu
docker compose pull
docker compose up -d
```

Your data stays, and the database is updated at the next start. Back up first: an older version
refuses to open a database from a newer one, so the backup is your way back.

A new version's image appears about five minutes after its release is published on GitHub. If
the foot of the page still shows the old version after an update, wait a few minutes and run the
two commands again.

**From 3.0.0-preview.2, IBRAMENU uses HTTPS.** Your old `http://` address still works: it shows
a short page about the warning your browser gives once, and then takes you to `https://` on the
same port. You stay signed in, connected servers are not affected, and a reverse proxy in front
keeps working. [HTTPS in the guide](docs/https.md#https) covers your own certificate and turning it
off, for which you download `compose.yaml` again.

After an update, the card of a Linux server says when a newer agent is ready for it. **Update the
agent** works on servers whose system is set to `manage`. The agent only accepts a program that
the project signed, and undoes the update by itself if the new one cannot reach IBRAMENU.

To stay on one version, put `IBRAMENU_VERSION=3.0.0-preview.1` in a file named `.env` beside
`compose.yaml`.

Installed without Docker? `sudo sh /usr/local/lib/ibramenu/install.sh` updates it. From the
preview after 3.0.0-preview.1, administrators see a notice on the page when a newer version is
out. [Update](docs/update.md) has the details, and says what the daily check sends (nothing about
your installation) and how to turn it off.

## Move from a build of the code to the image

If you ran `docker compose up -d --build` in `ibramenu/platform` before, your account,
connections and history are in the Docker volume `platform_ibramenu-data`. The image can use that
volume as it is. Nothing is copied, and the old way keeps working if you want to go back.

```bash
# 1. In the old folder: back up, then stop the old container. Do NOT add --volumes.
cd ibramenu/platform
docker compose stop
docker run --rm -v platform_ibramenu-data:/data:ro -v "$PWD":/backup alpine tar czf /backup/ibramenu-backup.tar.gz -C /data .
docker compose down

# 2. In a new folder: get the compose file, and point it at the old volume.
mkdir ~/ibramenu-preview && cd ~/ibramenu-preview
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/release/compose.yaml
echo 'IBRAMENU_VOLUME=platform_ibramenu-data' > .env
docker compose up -d
```

Docker warns that the volume "already exists but was created for project platform". That is
expected, and it is the point.

Sign in as before. If you see the first-setup page instead, the new container is not using your
old volume: run `docker compose down`, check the name with `docker volume ls | grep ibramenu`, put
that name in `.env`, and start again. If you changed the address or the ports in the old `.env`,
copy those lines into the new one.

Linux servers reconnect by themselves, because IBRAMENU keeps its key and its address. Their
agents came from your own build, though, and such agents never update themselves. To get an agent
that does, remove each server once and add it again: run
`/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` on it as root, then use **Show the
command** on the Linux servers page. Apps and Docker on that server are not touched by this.

Installed without Docker, with the service file? From the second preview on, the
[install script](docs/install.md#without-docker) takes that installation over and keeps its data,
and updates it from then on.

## What works

[What is proven](docs/proven.md) says for each of these how far it has been tried, in the checks
and on real machines. Read it before you trust a feature with something that matters.

- **Proxmox:** connect a server with one command that sets up its accounts. Overview of nodes,
  guests, storage and backup jobs, and what needs attention. Start, shut down, restart and stop
  guests. Take, roll back to and delete snapshots. Back up a guest.
- **Create:** a container or a virtual machine from a template, and set it up as a server that
  IBRAMENU manages, with Docker if you want.
- **Linux servers** (Debian and Ubuntu): system facts, services and logs, package updates that
  you approve, and patch runs over several servers that stop at the first failed health check.
- **Docker:** Compose projects, containers and their logs, images, networks and volumes. Start,
  stop, restart and update containers.
- **Apps:** install, change and remove the apps in the catalogue (57 so far), and take over apps that
  IBRAMENU 2 installed.
- **Maintenance:** scheduled checks with a report, patch windows, and workflows that back up,
  update and check each server in a row.
- **New in the second preview:** Home with what needs attention,
  restoring a backup as a new guest, a new virtual machine with Docker and a bundle of apps,
  reboot from Home, alerts on a phone, installing to a phone's home screen, downloading a
  container template and resizing a guest.
- **New in the third preview:** Stop for a backup, a restore, a download and a create run.
  The QEMU guest agent for new virtual machines and a console password for new containers.
  First steps on each app's tile, a warning before an app is opened to the internet, and a
  choice of the address an app answers on. Every disk of a server shown and watched, an alert
  when an app stops working, and **Remove unused images**. Home's "Last 24 hours". Results
  shown where you pressed, and a Proxmox page that starts with your guests on a phone.
- **Sign-in:** people with roles (viewer, operator, administrator), with optional two-factor
  codes and recovery codes.

## Be careful with

- **Rolling back or deleting a snapshot, and removing an app with its data.** These cannot be
  undone. IBRAMENU asks first, and so should you.
- **Patch runs and patch windows.** Nothing is rolled back on a server whose update fails. Before
  a patch run, take the snapshot that the page offers. A patch window takes none.
- **`manage` for Docker on a server.** Whoever controls Docker controls the server, so this is
  as good as giving IBRAMENU root there. Leave servers on `read-only` where looking is enough.
- **Setting up a new guest from the Create page.** For its first sign-in, IBRAMENU trusts
  whichever machine answers at the address you gave the guest. Use it on a network where nobody
  else can take that address.
- **Taking over a 2.x app.** Try it on a copy or a snapshot of the server first. The old files
  are kept in `/var/lib/ibramenu-apps/<app>/version-2/`.
- **Traefik, SWAG and Cloudflare Tunnel.** The Apps page marks them "not tested yet", because
  nobody has run them with a real domain.
- **Proxmox VE 9 is the supported version.** Proxmox VE 8 has reached its end of life and is not
  tested: it may work, but update the node first.
- **Whatever [What is proven](docs/proven.md) marks "No".** Today that includes clusters, a
  node that is off, ARM servers, **Update all agents**, undoing an app update, and installing
  several apps at once. They pass the checks. Reports from these are especially welcome.
- **Things can change between previews.** Read the release notes before you update.

Everything that is not built yet is listed under
[What it does not do yet](docs/limits.md).

## Report a problem

[When something goes wrong](docs/troubleshooting.md) lists the common problems and how to fix
them. If yours isn't there, open an [issue](https://github.com/ibracorp/ibramenu/issues) and say:

- the version at the foot of the page, and your Proxmox VE version if it is about Proxmox,
- what you did, what you expected and what happened,
- the lines around the problem from `docker compose logs ibramenu`, and for a Linux server from
  `sudo journalctl -u ibramenu-agent --since "10 minutes ago"`.

From the second preview on, the **Help** page (under **Settings**) has the links, and a
[diagnostics file](docs/troubleshooting.md#the-diagnostics-file) to attach. It holds versions,
counts and states, and no names, addresses, tokens or passwords, so it is safe to post.

Logs are different. Look through them before you post them, and take out anything private, such
as addresses, names and the setup code.
