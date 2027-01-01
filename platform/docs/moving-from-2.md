# Moving from IBRAMENU 2

IBRAMENU 2 is the menu in your terminal. IBRAMENU 3 is a web interface, and a different program.
You don't have to choose on one day: both can run at the same time, and 3.0 changes nothing that
2.x installed until you tell it to take over an app. This page takes you across one app at a time.

IBRAMENU 3.0 is still an early preview. Moving an app you depend on is the moment to be careful:
take a backup first, and start with an app you could live without for an evening.

## What changes, and what stays

| | IBRAMENU 2 | IBRAMENU 3 |
|---|---|---|
| Where you use it | `ibramenu` in a terminal on the server | A web page, from any device on your network |
| What it looks after | Apps on the one server it is installed on | Proxmox servers, Linux servers, Docker and apps, in one place |
| Where apps keep their data | `/opt/appdata/<app>/` | The same folder. Nothing is moved |
| How apps run | Docker Compose | Docker Compose |
| Updates of an app | Watchtower, or by hand | You press **Update**, with a restore point to go back to |
| Systems | Ubuntu 22.04 | Debian and Ubuntu for the servers it manages |

Your apps, their data and their addresses stay where they are. An app that is taken over keeps
its port, its passwords and its data folder.

## Before you start

1. **Update IBRAMENU 2 to 2.5** with `ibraupdate`. It has security fixes that 3.0 does not make
   for you. If you installed Code Server, Traefik or Dockerproxy with 2.4 or earlier, follow the
   [security notes on the main page](../../README.md#security) first.
2. **Back up the server.** A snapshot of the virtual machine is the simplest. Otherwise stop the
   apps and copy `/opt/appdata` somewhere safe.
3. **Write down what you changed by hand.** If you edited an app's `compose.yaml` yourself, for
   example to add a folder or a setting, IBRAMENU 3 will not know about it: see
   [What is not carried over](#what-is-not-carried-over).

## 1. Install IBRAMENU 3

Follow [Install](install.md). A small virtual machine or container of its own is the tidy choice,
and what we recommend when you have Proxmox. The server that runs IBRAMENU 2 works as well: it
already has Docker, so use the Docker way. IBRAMENU 3 uses ports 8090 and 8443. If one of your
apps has 8090, put `IBRAMENU_PORT=8091` in the `.env` file beside `compose.yaml`.

Then do the [first setup](first-setup.md). Connecting Proxmox is optional: skip it if you only
want your apps.

## 2. Add the server with your apps

Open **Linux servers** and press **Show the command**. Before you run the command on the server
that IBRAMENU 2 installed apps on, change the end of it from `--docker read-only` to
`--docker manage`. Without that, IBRAMENU 3 can look at your apps and not touch them.
[Linux servers](linux-servers.md) explains what each word allows.

`manage` for Docker is as good as root on that server, because whoever controls Docker controls
the machine. That is no more than IBRAMENU 2 had: its menu ran as root.

A minute later, the server's card shows its containers under **Docker**. Every app that
IBRAMENU 2 installed is there as a Compose project, whether or not IBRAMENU 3 has a recipe for
it. You can already read logs, and start, stop and update them from here.

## 3. Take over your apps, one at a time

Open **Apps** and choose the server. An app that IBRAMENU 2 installed, and that the catalogue
has a recipe for, says "installed by IBRAMENU 2" and offers **Take over**.

1. Press **Take over**, then **Check**. Nothing changes yet. The server reads the old `.env` and
   `compose.yaml` as text, never runs them, and shows what it would do: which values it keeps
   (ports, passwords, folders), which version the app moves to, and anything in the way.
2. Read the note about the app's version, if there is one. Some apps move to a newer version on
   the way, and a few of those change their data in a way that can't be undone without your
   backup. Uptime Kuma is one: version 2 converts the database of version 1 at its first start.
3. Compare the folders in the check with what the app used before, above all a media library or
   a downloads folder outside `/opt/appdata`. Fill them in if they are missing.
4. Press **Take over**. The server saves the old files, writes the new ones, downloads the
   images, removes the old containers and starts the app on the same data.
5. Open the app and check that it is as you left it.

If the app does not answer after the take-over, the server puts the old files back and starts
the old containers again by itself. The old files are also kept in
`/var/lib/ibramenu-apps/<app>/version-2/` afterwards.

**How well tested is this?** Taking over has been run with real Docker for Vaultwarden, in both
directions: a take-over that worked and one that was made to fail and went back. For the other
apps it has passed the automatic checks of the recipes only. So: backup first, one app at a
time, and please [tell us](https://github.com/ibracorp/ibramenu/issues) how each one went.

Some apps ask for more than a folder and a port, such as the Docker socket (Portainer, Traefik)
or the host's network (Plex). The server refuses those until its policy file allows them. The
check says exactly which line to add to `/etc/ibramenu-agent/policy.json` on that server:
see [Apps](apps.md).

## What is not carried over

- **Apps without a recipe yet.** The catalogue has 57 apps. Not in it yet: AdGuard Home,
  Organizr, Whisparr, Plex Meta Manager, qBittorrent with VPN and the Minecraft server. They
  keep running exactly as IBRAMENU 2 left them, and you can start, stop and update the ones
  that run in Docker under **Docker**.
- **Apps with a recipe that can't take over the old install.** Homarr, ClamAV and the Cloudflare
  tunnel have a recipe for a fresh install only. Overseerr and Jellyseerr have become Seerr,
  which is installed fresh too. Authentik from IBRAMENU 2 is too old to be taken over in one
  step: upgrade it release by release first, following Authentik's notes. Until then these also
  keep running as they are.
- **Your own edits to a `compose.yaml`.** The new file is written from the recipe and the values
  the old one had for ports, passwords and folders. Other changes you made by hand are in the
  saved copy under `version-2`, for you to compare.
- **The theme.park skins** that IBRAMENU 2 added to some apps.
- **Folders outside the app's own folder,** such as a media library, are not guessed. You fill
  them in during the check.
- **The server tools of the menu** (system information, benchmarks, the SMB mount, installing
  Docker). IBRAMENU 3 shows a server's system, services, updates and Docker instead, and can
  [create a new server with Docker](create.md) on Proxmox.
- **Watchtower.** IBRAMENU 3 tells you about image updates and you choose when to install them.
  Running Watchtower as well means two things update your apps. Once an app is taken over, let
  IBRAMENU 3 update it, so that there is a restore point to go back to.
  Watchtower leaves IBRAMENU 3 itself alone: its image and its `compose.yaml` carry the label
  that says so, because an update changes the database and should follow a backup.
  [Update](update.md#if-you-run-watchtower) has the details.

## After you have moved

- **Don't reinstall or update a taken-over app from the IBRAMENU 2 menu.** It would write the
  old files again, over what IBRAMENU 3 manages.
- **Keep IBRAMENU 2 or remove it, as you like.** `ibrauninstall` removes the menu. Your apps and
  `/opt/appdata` stay where they are. While you still have apps that 3.0 has no recipe for, the
  menu does no harm.
- **Supporters:** nothing changes for you, and everything in IBRAMENU 3 is free for everyone.

## Going back

Before a take-over: nothing has changed, so there is nothing to undo. Remove the agent with
`/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` on the server, as root, and remove
IBRAMENU 3 as [Install](install.md#remove-it) describes.

After a take-over, to return one app to how IBRAMENU 2 ran it: remove the app on the **Apps**
page **without** ticking "Also delete its data", copy the old files from
`/var/lib/ibramenu-apps/<app>/version-2/` back into `/opt/appdata/<app>/`, and run
`docker compose up -d` in that folder. If the app moved to a newer version meanwhile and
converted its data, the old version may not read it any more: that is what the backup from
[Before you start](#before-you-start) is for.
