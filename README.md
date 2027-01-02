<div align="center">

<img src="ibramenu-logo.png" alt="IBRAMENU logo" width="200">

# IBRAMENU

**Self-hosting made simple. Free and open source, for everyone.**

**Version 2.5**, the stable release: a friendly menu that installs self-hosted apps with Docker.<br>
**Version 3.0**, in early preview: one web interface for your whole homelab.

[![Tests](https://github.com/ibracorp/ibramenu/actions/workflows/tests.yml/badge.svg?branch=main)](https://github.com/ibracorp/ibramenu/actions/workflows/tests.yml)
[![License: GPL-3.0-or-later](https://img.shields.io/badge/license-GPL--3.0--or--later-blue)](LICENSE)
[![Stars](https://img.shields.io/github/stars/ibracorp/ibramenu)](https://github.com/ibracorp/ibramenu/stargazers)
[![Discord](https://img.shields.io/discord/595508571135803403?label=Discord&logo=discord&logoColor=white)](https://discord.gg/VWAG7rZ)

[Install 2.5](#install) ·
[Try the 3.0 preview](#try-the-preview) ·
[Apps](#apps) ·
[Roadmap](#roadmap) ·
[Free for everyone](#free-for-everyone) ·
[Contributing](#contributing) ·
[Discord](https://discord.gg/VWAG7rZ)

<br>

<a href="docs/images/preview-home.webp"><img src="docs/images/preview-home.webp" alt="The Home page of IBRAMENU 3.0: how many servers need attention, pending updates, guests without a backup job, and a list of what to fix with a link beside each" width="900"></a>

<sub>The 3.0 early preview, with example servers. <a href="#version-30">See more of it</a>.</sub>

</div>

---

## Which version is for me?

| | Version 2.5 | Version 3.0 |
|---|---|---|
| **What it is** | A menu in your terminal | A web interface |
| **What it does** | Installs about 40 apps on one server | Manages Proxmox, Linux servers, Docker and apps in one place |
| **Status** | Stable | Early preview, for testing |
| **Choose it if** | You want something to rely on today | You want to try what is next and help shape it |
| **Get it** | [Install 2.5](#install) | [**Try the preview**](#try-the-preview), or the [live demo](https://demo.ibramenu.io) |

The two are separate. Trying 3.0 does not change a 2.x install.

> [!WARNING]
> **Did you install Code Server, Traefik or Dockerproxy with version 2.4 or earlier?** Each has a security problem that
> updating alone does not fix. [See what to do](#security), starting with Code Server.

## What is IBRAMENU?

IBRAMENU takes the hard part out of running your own apps. In version 2.5, you pick an app from a menu, and IBRAMENU
writes the Docker Compose file, starts the app and shows you its address.

- **About 40 apps,** from Plex and Jellyfin to Vaultwarden and Uptime Kuma.
- **Plain Docker Compose.** Every app gets its own folder in `/opt/appdata`, with a normal `compose.yaml` that you
  can read, edit and run without IBRAMENU.
- **Server tools too,** such as system information, updates, benchmarks and basic Docker controls.
- **No account and no cloud service** needed to run it.

## Install

These steps install **version 2.5**, the stable release. For 3.0, see [Try the preview](#try-the-preview).

You need a server running **Ubuntu 22.04** and a user with `sudo` rights. Docker is installed for you if it is missing.

```bash
wget -qO ibrainit.sh https://raw.githubusercontent.com/ibracorp/ibramenu/main/ibrainit.sh
less ibrainit.sh   # optional: read it before you run it
sudo bash ibrainit.sh
```

Reboot after the first install, then open the menu:

```bash
ibramenu
```

Type a number to open a menu or install an app, `B` to go back, or `X` to exit.

| Command | What it does |
|---|---|
| `ibramenu` | Opens the menu |
| `ibraupdate` | Updates IBRAMENU and keeps your Docker network. If the download fails, the menu you have stays as it is |
| `ibrauninstall` | Removes IBRAMENU. Your apps and `/opt/appdata` stay where they are |

> [!CAUTION]
> The installer and menu run as root, and some apps start without a login. Keep new apps on your local network
> until you have set a password, and do not open them directly to the internet.

### Supported systems

| System | Status |
|---|---|
| Ubuntu 22.04 | Recommended |
| Ubuntu 20.04 | Works, but standard Ubuntu support has ended |
| Debian 12 and 13 | Experimental. Installing IBRAMENU and Docker is tested automatically, but most apps are not |
| Other versions | Untested. The installer asks before it continues |
| Unraid and others | Not supported. The [container](#run-it-in-a-container) may work |

### Run it in a container

<details>
<summary>Experimental, for systems that are not supported</summary>
<br>

This is a work in progress, and it gives the container control of Docker on your server.

```bash
git clone https://github.com/ibracorp/ibramenu.git
cd ibramenu
```

In `compose.yaml`, remove the `#` in front of `- /opt/appdata:/opt/appdata`, so that your app files are kept outside the
container. Then start it and open the menu:

```bash
docker compose up -d --build
docker exec -it ibramenu /opt/ibracorp/ibramenu/ibramenu.sh
```

</details>

### Settings and debug log

<details>
<summary>Change the Docker network, or record more detail</summary>
<br>

Set these when you start the menu:

| Setting | What it does |
|---|---|
| `IBRAMENU_DOCKER_NETWORK` | Uses a different Docker network from the default, `ibranet` |
| `IBRAMENU_DEBUG=1` | Writes extra detail to `/opt/appdata/ibramenu/ibramenu.log` |

```bash
sudo IBRAMENU_DEBUG=1 /opt/ibracorp/ibramenu/ibramenu.sh
```

</details>

## Apps

These are the apps in version 2.5. The 3.0 preview has its own catalogue, with 57 apps so far.

| Category | Apps |
|---|---|
| Media players | Plex, Jellyfin, Emby, Plex Meta Manager |
| Media requests | Overseerr, Jellyseerr, Ombi, Wizarr |
| Media libraries | Sonarr, Radarr, Lidarr, Prowlarr, Whisparr, plus 4K versions of Sonarr and Radarr |
| Downloads | qBittorrent, qBittorrent with VPN, SABnzbd, Unpackerr |
| Networking | Traefik, SWAG, Nginx Proxy Manager, Cloudflare Tunnel, AdGuard Home, Dockerproxy |
| Security | Authentik, Vaultwarden, ClamAV |
| Monitoring | Uptime Kuma, Tautulli, Dozzle |
| Docker | Portainer, Watchtower |
| Dashboards and tools | Homarr, Organizr, FreshRSS, Linkwarden, code-server |
| Reading | Komga, Komf |

There is also a Minecraft modpack server (FTB Direwolf20 1.19). Some of these projects have moved on since they were
added, so check an app's own page before you rely on it.

> [!WARNING]
> **Watchtower is no longer maintained.** Its makers closed the project in December 2025, so it gets no more fixes, and
> on Docker 29 and later it is reported to stop with an error. The menu tells you this before it installs it.
> **If you move to IBRAMENU 3, remove Watchtower first:** it updates every container at 3 am and would update
> IBRAMENU 3 by itself. To remove it, run `cd /opt/appdata/watchtower && sudo docker compose down`.

## Version 3.0

Running a homelab usually means jumping between Proxmox, SSH, a Docker tool, a monitoring page and a folder of scripts.
**IBRAMENU 3.0 brings that work into one web interface,** where you can act on what you see and not only look at it.

The [third early preview](https://github.com/ibracorp/ibramenu/releases/tag/v3.0.0-preview.3) is out, and everyone is welcome to try it.

**[Try the live demo at demo.ibramenu.io](https://demo.ibramenu.io)**, with nothing to install. You get a private copy with
made-up servers, so try anything. It resets after 30 minutes.

<table>
<tr>
<td width="50%"><a href="docs/images/preview-proxmox.webp"><img src="docs/images/preview-proxmox.webp" alt="A Proxmox server with its nodes, storage and guests, and buttons to shut down, restart, snapshot, back up and resize each guest"></a><br><b>Run Proxmox.</b> Nodes, storage and guests, with power, snapshots, backups and restores.</td>
<td width="50%"><a href="docs/images/preview-create.webp"><img src="docs/images/preview-create.webp" alt="The form that creates a server, with Docker ticked and the Media server bundle of apps chosen"></a><br><b>Create a server with its apps.</b> From a template to a running server with Docker and a bundle of apps, in one go.</td>
</tr>
<tr>
<td width="50%"><a href="docs/images/preview-apps.webp"><img src="docs/images/preview-apps.webp" alt="The Apps page: the apps on a server with their first steps, and the catalogue with search, categories and install buttons"></a><br><b>Install apps.</b> Choose from 57 apps, update them on a schedule, and undo an update that went wrong.</td>
<td width="50%"><a href="docs/images/preview-maintenance.webp"><img src="docs/images/preview-maintenance.webp" alt="A nightly check report that lists a failed service, pending updates and a guest without a backup"></a><br><b>Stay on top of maintenance.</b> Scheduled checks, workflows and alerts on your phone tell you what needs attention.</td>
</tr>
</table>

<sub>Screenshots of 3.0.0-preview.3 with example data. Select one to enlarge it.</sub>

### Try the preview

You need a machine with Docker on the same network as your servers, such as a small VM. IBRAMENU uses about 35 MB of memory.

> [!CAUTION]
> **This is for testing, so expect some rough edges.** Start with a test guest or a spare server, not one you depend on.
> Use it only on a network you trust or over a VPN, and never open it to the internet.

```bash
mkdir ibramenu && cd ibramenu
curl -fsSLO https://github.com/ibracorp/ibramenu/releases/download/v3.0.0-preview.3/compose.yaml
docker compose up -d
docker compose logs ibramenu    # shows the setup code
```

Open `https://<address of the machine>:8090`. Your browser warns once about the certificate that IBRAMENU made for itself.
Enter the setup code and create your account. It starts read-only, and you choose what it may change.

Only want a look? Open the [live demo](https://demo.ibramenu.io), or run the same demo on your own machine. It is the real
interface with made-up servers, and nothing in it reaches a real machine:

```bash
docker run --rm -p 8090:8090 ghcr.io/ibracorp/ibramenu:preview demo
```

No Docker? The [install page](https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/install.md) has one command for a
Proxmox node, and one for Debian or Ubuntu.

Please read the [preview guide](https://github.com/ibracorp/ibramenu/blob/v3/platform/PREVIEW.md) first. It covers what has been
tested, what to be careful with, and how to update or remove it.

**Tell us how it goes.** [Open an issue](https://github.com/ibracorp/ibramenu/issues) for a problem, or share ideas on
[Discord](https://discord.gg/VWAG7rZ). IBRAMENU 3 supports Proxmox VE 9. Proxmox VE 8 is untested: it reached its end of life in
August 2026. Reports from clusters and ARM servers are especially welcome, because we have not tried those on real hardware yet.

### How it works

```mermaid
flowchart LR
    You([Your browser]) --> I[IBRAMENU 3.0]
    I -->|official API| P[Proxmox VE]
    I <-->|small agent| L[Linux servers]
    I <-->|small agent| D[Docker hosts]
    P -.-> L
    L -.-> D
    D -.-> C[Projects and containers]
```

**What it means for you**

- **One place to work.** Go from a Proxmox node to a VM, to its Docker host, to a single container.
- **Guided setup.** Create a server, add Docker and install a bundle of apps, in one flow.
- **Safe by design.** It starts read-only. Risky actions ask for confirmation, and each server sets its own limit on what
  IBRAMENU may do there.
- **Light to run.** One program and one database file, with no extra services to look after.
- **Never locked in.** If IBRAMENU goes away, your servers, apps and backups keep running as normal.

### Roadmap

| Step | What you can do | Status |
|---|---|---|
| 2.5 | Install and update 2.x with security and reliability problems fixed | [**Released**](docs/release-notes-2.5.md), then [2.5.1](docs/release-notes-2.5.1.md) |
| 1 | See your Proxmox nodes, guests, storage and health | In the preview |
| 2 | Start, stop, snapshot and back up guests | In the preview |
| 3 | Manage Linux servers: services, logs and approved updates | In the preview |
| 4 | Manage Docker containers, projects and image updates | In the preview |
| 5 | Install apps from a new catalogue, and bring in your 2.x apps | In the preview |
| 6 | Create a VM or LXC, with Docker if you want it | In the preview |
| 7 | Schedule checks and patch windows | In the preview |
| 8 | A Home page, alerts on your phone, usage graphs and a phone layout | In the preview |
| 9 | Workflows, restoring backups, undoing app updates and rebooting servers | In the preview |
| 10 | HTTPS, roles for other people, and backups of IBRAMENU itself | In the preview |
| 11 | A server with its apps in one go, and 57 apps in the catalogue | In the preview |
| 12 | Stop a long job, alerts when an app stops, first steps for each app, and results shown where you pressed | In the preview |
| 3.0 | The full release, after more features, more testing and an outside security review | Planned |

There is no date for the full release yet. What you report from the preview helps decide what comes first.

<details>
<summary><b>I use 2.x. What happens to my setup?</b></summary>
<br>

Nothing changes. The Bash menu stays available, and 3.0 is separate from it. If you add your server to 3.0, it finds
apps you installed with 2.x and lets you choose whether to take over each one, with its data left in place. While 3.0 is a
preview, try that on a copy or a snapshot first.

</details>

<details>
<summary><b>What is 3.0 built with?</b></summary>
<br>

A single Go program with a built-in React interface and an SQLite database, plus an optional small agent for Linux and Docker
hosts. Proxmox is managed through its official API. Apps are described in plain YAML and Compose files, so
adding one does not require writing Go. The code is on the [`v3` branch](https://github.com/ibracorp/ibramenu/tree/v3/platform).

</details>

## Free for everyone

**IBRAMENU is becoming completely free for the community.** We are ending the paid Supporter edition. There will be one
edition with every feature, and no paid tier.

**Already a supporter?** Nothing changes for you. Thank you for helping this project get here.

The 2.x menu still has a Supporter section, which only opens for people who already have a token. It will be opened up in a
later update, so please do not buy a token to use it.

## In memory of DiscDuck

```text
              _
          .__(.)<
           \___)
    ~~~~~~~~~~~~~~~~~~~
```

DiscDuck helped build IBRAMENU, and his name is still at the top of almost every script in it. DiscDuck has since
passed away, and is missed.

**How we use AI.** Since then, we have used AI tools to help keep the project alive. They help us write code, tests and
documentation, including this page. People still decide where the project goes, and a maintainer approves every
change before it is merged. If something looks wrong, please tell us.

## Contributing

You do not need to be a developer to help.

- **Suggest an app or feature** by [opening an issue](https://github.com/ibracorp/ibramenu/issues).
- **Report a bug** there too. Include your IBRAMENU version, your operating system and the
  debug log if you have one.
- **Fix something.** Fork the repository, make a small change on its own branch, and open a pull request against `main` that
  says what you changed and how you tested it.

To add an app to 2.x, copy a simple one such as [Dozzle](MenuOptions/Submenu%20Tools/Dozzle/Dozzle.sh) and change its
settings. Run the checks before you open a pull request. They need Docker Compose, but do not install anything on
your machine:

```bash
for test in tests/test-*.sh; do "$test" || break; done
```

[CONTRIBUTING.md](CONTRIBUTING.md) has more, including how to work on version 3.0, and
[CHANGELOG.md](CHANGELOG.md) lists what changed in each version.

## Security

**Found a security problem?** Please do not post the details in public.
[Report it privately on GitHub](https://github.com/ibracorp/ibramenu/security/advisories/new) instead.

**Notices for current users**

- [Cloudflare token shared with other apps](docs/security-traefik-token.md): affects anyone who
  installed Traefik from version 2.4 or earlier. Updating alone does not fix apps already installed.
- [Docker API open to the network through Dockerproxy](docs/security-dockerproxy-port.md): affects
  anyone who installed Dockerproxy from version 2.4 or earlier. It also needs a manual step.
- [Code Server installed without a password](docs/security-code-server-password.md): affects anyone
  who installed Code Server from version 2.4 or earlier. **Fix this one first.**
- [Apps installed without AppArmor protection](docs/security-apparmor.md): affects most apps
  installed from version 2.4 or earlier. Less urgent than the notices above.
- [Saved passwords and tokens readable by other users](docs/security-saved-secrets.md): matters if
  other people can log in to your server. Needs one command for apps already installed.
- [Traefik stops working after a restart](docs/fix-traefik-start.md): not a security problem. Affects
  anyone who installed Traefik from version 2.4 or earlier and now runs Traefik 3.

## Help and community

- [Discord](https://discord.gg/VWAG7rZ) for questions, ideas and help from other users
- [IBRADOCS](https://docs.ibracorp.io) for self-hosting guides
- [YouTube](https://www.youtube.com/@IBRACORP) for video tutorials

## Credits

Created by [Sycotix](https://github.com/ibracorp-sycotix), and built with [DiscDuck](https://github.com/DiscDuck),
[Taos15](https://github.com/taos15) and [everyone who has contributed](https://github.com/ibracorp/ibramenu/graphs/contributors).

IBRAMENU also stands on the work of the people behind the apps it installs. If you rely on one, consider supporting it.

## License

[GPL-3.0-or-later](LICENSE): the GNU General Public License, version 3 or any later version.
You are free to use, change and share IBRAMENU under its terms. If you share a changed version,
share its code under the same licence.

The names and logos of IBRAMENU™ and IBRACORP™ are not part of the licence. A changed version that
you share needs a name of its own: see [Names and logos](TRADEMARKS.md).

<div align="center">
<br>

Another fine product brought to you by **IBRACORP™**

</div>
