<div align="center">

<img src="ibramenu-logo.png" alt="IBRAMENU logo" width="300">

# IBRAMENU

**Self-hosting made simple. Free and open source, for everyone.**

Today, a friendly menu that installs self-hosted apps with Docker.<br>
Next, one web interface for your whole homelab.

[![Tests](https://github.com/ibracorp/ibramenu/actions/workflows/tests.yml/badge.svg?branch=main)](https://github.com/ibracorp/ibramenu/actions/workflows/tests.yml)
[![License: GPL-3.0](https://img.shields.io/badge/license-GPL--3.0-blue)](LICENSE)
[![Stars](https://img.shields.io/github/stars/ibracorp/ibramenu)](https://github.com/ibracorp/ibramenu/stargazers)
[![Discord](https://img.shields.io/discord/595508571135803403?label=Discord&logo=discord&logoColor=white)](https://discord.gg/VWAG7rZ)

[Install](#install) ·
[Apps](#apps) ·
[Version 3.0](#version-30) ·
[Free for everyone](#free-for-everyone) ·
[Contributing](#contributing) ·
[Discord](https://discord.gg/VWAG7rZ)

</div>

---

> [!IMPORTANT]
> **What works today is version 2.x, the Bash menu.** Version 3.0 is planned and approved, but there is
> nothing to install yet. This page always says which one it is talking about.

> [!WARNING]
> **Did you install Code Server, Traefik or Dockerproxy with version 2.4 or earlier?** Each has a security problem that
> updating alone does not fix. [See what to do](#security), starting with Code Server.

## What is IBRAMENU?

IBRAMENU takes the hard part out of running your own apps. Pick one from a menu, and IBRAMENU writes the
Docker Compose file, starts the app and shows you its address.

- **About 40 apps,** from Plex and Jellyfin to Vaultwarden and Uptime Kuma.
- **Plain Docker Compose.** Every app gets its own folder in `/opt/appdata`, with a normal `compose.yaml` that you
  can read, edit and run without IBRAMENU.
- **Server tools too,** such as system information, updates, benchmarks and basic Docker controls.
- **No account and no cloud service** needed to run it.

## Install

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
| `ibraupdate` | Updates IBRAMENU. When it asks for the Docker network, type `ibranet`, or your own network name if you changed it. Do not leave it blank |
| `ibrauninstall` | Removes IBRAMENU. Your apps and `/opt/appdata` stay where they are |

> [!CAUTION]
> The installer and menu run as root, and some apps start without a login. Keep new apps on your local network
> until you have set a password, and do not open them directly to the internet.

### Supported systems

| System | Status |
|---|---|
| Ubuntu 22.04 | Recommended |
| Ubuntu 20.04 | Works, but standard Ubuntu support has ended |
| Debian | Experimental, and last checked on versions 10 and 11. Install [Docker for Debian](https://docs.docker.com/engine/install/debian/) first, because the IBRAMENU installer uses Ubuntu's Docker packages |
| Other versions | Untested. The installer asks before it continues |
| Unraid and others | Not supported. The [container](#run-it-in-a-container) may work |

### Known problems in 2.4

- **Traefik** does not start with its current version, because of an outdated setting.
- **Linkwarden** cannot reach its database.

These are on the list for 2.5, the repair release that comes before 3.0.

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

## Version 3.0

Running a homelab usually means jumping between Proxmox, SSH, a Docker tool, a monitoring page and a folder of scripts.
**IBRAMENU 3.0 aims to bring that work into one web interface,** where you can act on what you see and not only look at it.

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
- **Guided setup.** Create a server, install Docker, deploy an app and check that it is backed up, in one flow.
- **Safe by design.** It starts read-only. Risky actions ask for confirmation, and each server sets its own limit on what
  IBRAMENU may do there.
- **Light to run.** One program and one database file, with no extra services to look after.
- **Never locked in.** If IBRAMENU goes away, your servers, apps and backups keep running as normal.

### Roadmap

Each step should be useful on its own, and the next one starts when the last one works. There are no dates yet.

| Step | What you will be able to do | Status |
|---|---|---|
| 2.5 | Install and update 2.x with security and reliability problems fixed | **In progress** |
| 1 | See your Proxmox nodes, guests, storage and health | Planned |
| 2 | Start, stop, snapshot and back up guests | Planned |
| 3 | Manage Linux servers: services, logs and approved updates | Planned |
| 4 | Manage Docker containers, projects and image updates | Planned |
| 5 | Install apps from a new catalogue, and bring in your 2.x apps | Planned |
| 6 | Create a VM or LXC, through to a running and backed-up app | Planned |
| 7 | Schedule maintenance and automate routine work | Planned |

Steps 1 to 6 will be public previews. Version 3.0 is the full release after step 7 and an outside security review.

<details>
<summary><b>I use 2.x. What happens to my setup?</b></summary>
<br>

Nothing changes for now. The Bash menu stays available, and 3.0 is being built separately from it. The plan is for 3.0 to find
apps you installed with 2.x and let you choose whether to bring each one in, with its data left in place.

</details>

<details>
<summary><b>What will 3.0 be built with?</b></summary>
<br>

A single Go program with a built-in React interface and an SQLite database, plus an optional small agent for Linux and Docker
hosts. Proxmox is managed through its official API. Apps will be described in plain YAML and Compose files, so
adding one will not require writing Go.

</details>

## Free for everyone

**IBRAMENU is becoming completely free for the community.** We are ending the paid Supporter edition. There will be one
edition with every feature, and no paid tier.

**Already a supporter?** Nothing changes for you. Thank you for helping this project get here.

The 2.x menu still has a Supporter section that asks for a token. It will be opened up in a later update, so please do not
buy a token to use it.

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

[GPL-3.0](LICENSE). You are free to use, change and share IBRAMENU under its terms.

<div align="center">
<br>

Another fine product brought to you by **IBRACORP™**

</div>
