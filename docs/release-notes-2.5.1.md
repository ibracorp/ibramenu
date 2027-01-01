# IBRAMENU 2.5.1

A small security and reliability release for the Bash menu. It adds no new apps.

## Update

Run `ibraupdate`. This one time it still asks for the Docker network: type `ibranet`, or your own
network name if you changed it. From the next update on, it keeps the name and does not ask.

Updating does not restart or change apps you already installed.

## What you need to do

| You did this with 2.5 or earlier | Do this |
|---|---|
| Ran "All Steps in One" or "Install Docker Compose" | Open the menu. If it says "An old Docker Compose from 2022 is in the way", open Basic Install Steps and choose Install Docker Compose once. Your apps keep running |
| Installed Watchtower and want to move to IBRAMENU 3 | Remove Watchtower first: `cd /opt/appdata/watchtower && sudo docker compose down` |

## Security

- The benchmarks download their script over HTTPS only. Before, the download could be changed on
  the way by someone on the same network, and it ran as root.

## Fixes

- "Install Docker Compose" and "All Steps in One" use Docker's own Compose package. They no longer
  download Docker Compose 2.2.3 from January 2022, which was used in place of the current one, or
  the retired "Compose CLI", which sat in front of the `docker` command.
- `ibraupdate` downloads the new version first and swaps it in after. If the download fails, the
  menu you have stays as it is. Before, a failed download removed the menu.
- `ibraupdate` keeps your Docker network and only asks for a name when none is saved.

## Watchtower is no longer maintained

Its makers closed the project in December 2025, so it gets no more fixes, and on Docker 29 and later
it is reported to stop with "client version 1.25 is too old". The menu now says so and asks before
it installs or runs Watchtower. It is still there if you want it.

If you move to IBRAMENU 3, remove Watchtower first. It updates every container at 3 am, and would
update IBRAMENU 3 by itself. IBRAMENU 3 updates your apps for you, when you choose.

## Known limits

The known limits of [version 2.5](release-notes-2.5.md) still apply.

## Tested on

Ubuntu 22.04 and 24.04, Debian 12 and 13: installing Docker and IBRAMENU, and replacing the old
Docker Compose, in automatic tests. The update from version 2.5 is tested with its own updater.
