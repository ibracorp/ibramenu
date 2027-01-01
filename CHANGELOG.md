# What changed in IBRAMENU

The newest version is at the top. This page covers **IBRAMENU 2**, the menu in your terminal.
**IBRAMENU 3**, the web interface in early preview, has its own list:
[what changed in IBRAMENU 3](https://github.com/ibracorp/ibramenu/blob/v3/platform/CHANGELOG.md).

Every published version also has a page under
[Releases](https://github.com/ibracorp/ibramenu/releases).

## 2.5.1

January 2027. A small security and reliability release. It adds no new apps.

Update with `ibraupdate`. This one time it still asks for the Docker network: type `ibranet`, or your
own network name if you changed it. Updating does not restart or change apps you already installed.

### Security

- The benchmarks download their script over HTTPS only. Before, the download could be changed on
  the way by someone on the same network, and it ran as root.

### Fixed

- "Install Docker Compose" and "All Steps in One" use Docker's own Compose package. They no
  longer download Docker Compose 2.2.3 from January 2022, which was used in place of the current
  one. **If you ran one of them before,** the menu tells you when the old one is still there:
  open Basic Install Steps and choose Install Docker Compose once. Your apps keep running.
- `ibraupdate` downloads the new version first and swaps it in after. If the download fails, the
  menu you have stays as it is. Before, a failed download removed the menu.
- `ibraupdate` keeps your Docker network and only asks for a name when none is saved.

### Changed

- Watchtower is no longer maintained: its makers closed the project in December 2025. The menu
  says so and asks before it installs or runs it. If you move to IBRAMENU 3, remove Watchtower
  first, because it would update IBRAMENU 3 by itself at 3 am:
  `cd /opt/appdata/watchtower && sudo docker compose down`

## 2.5

28 December 2026. A security and reliability release. It adds no new apps.

Update with `ibraupdate`. When it asks for the Docker network, type `ibranet`, or your own network
name if you changed it. Blank means `ibranet`. Updating does not restart or change apps you
already installed, and some of them need a step from you: see [Security](README.md#security).

### Security

- Apps no longer receive the Cloudflare token, domain and email address saved for Traefik.
- Dockerproxy is only reachable by other containers.
- Code Server always has a password.
- Apps keep Docker's AppArmor protection, except inside an LXC, where it often stops them from
  starting.
- Saved passwords and tokens can only be read by root. `docker compose` commands in the folders
  of those apps now need `sudo`.

### Fixed

- Traefik starts with its settings and works with the current version.
- Docker installs correctly on Debian and on systems based on Debian or Ubuntu.
- Linkwarden reaches its database, and creates its own passwords.
- A blank network name during an update no longer breaks installing apps.
- Menus with 10 or more entries accept every choice.
- Links to pages that no longer exist are replaced.
- The Supporter Menu no longer sells anything. Existing tokens keep working.

### Known limits

- Installing Traefik again replaces changes you made to its settings files.
- Installing Authentik again creates a new database password, which does not match an existing
  database.
- Most apps are not started in the automatic tests.

## 2.4 and earlier

These versions were not written up. The
[history of the repository](https://github.com/ibracorp/ibramenu/commits/main) has every change.
