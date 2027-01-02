# IBRAMENU 3.0

The web platform that will follow the Bash menu: one page for your Proxmox VE servers, Linux
servers, Docker and apps. **This is an early version, for testing.** Use it on things you can afford
to lose: [What is proven](docs/proven.md) says how far each feature has been tried.

It shows the nodes, virtual machines, containers, storage and backup jobs of your Proxmox VE
servers, and what needs attention. It only reads, until you turn on more. Then it can start, stop,
snapshot, back up and create guests, look after Linux servers through a small agent, manage Docker
on them, install apps from a catalogue, run checks and updates on a schedule, and alert you on
your phone, in a chat or by email when something needs attention.

To use IBRAMENU today, see the [main page](../README.md). 3.0 is developed on the `v3` branch, so
nothing here can reach 2.x installs.

**Works with Proxmox VE 9.** Proxmox VE 8 has reached its end of life and is not tested.

**Early preview:** there is a ready-made image and an installer, so you install and update without
building anything. Read [the preview notes](PREVIEW.md) first: they say what to be careful with,
and how to report a problem. Coming from the Bash menu? See
[Moving from IBRAMENU 2](docs/moving-from-2.md).

## The guide

| Page | What it covers |
|---|---|
| [Look around first: the demo](docs/demo.md) | IBRAMENU with made-up servers, to try without risk |
| [Host a public demo](docs/public-demo.md) | A demo for a website: every visitor gets their own, and it resets |
| [Install](docs/install.md) | With Docker, without Docker, from the code, and how to remove it |
| [First setup](docs/first-setup.md) | The setup code, your account, connecting Proxmox, the tour, the menu, installing it on a phone, and the home page |
| [Update](docs/update.md) | The notice about a new version, updating IBRAMENU and the agents, going back |
| [Moving from IBRAMENU 2](docs/moving-from-2.md) | Taking over the apps that the Bash menu installed, one at a time |
| [Proxmox servers and guests](docs/proxmox.md) | What the setup command does, and start, stop, snapshot, back up and restore guests |
| [Create a container or a virtual machine](docs/create.md) | New guests from a template, set up as servers that IBRAMENU manages |
| [Linux servers](docs/linux-servers.md) | Adding a server, updates, services, updating the agent, patching several in a row |
| [Docker](docs/docker.md) | Compose projects, containers, images, networks and volumes on a server |
| [Apps](docs/apps.md) | Install, change, update, undo and remove apps from the catalogue |
| [Maintenance](docs/maintenance.md) | Scheduled checks, patch windows and workflows |
| [Proxmox Backup Server](docs/backup-server.md) | Datastores, verification and failed tasks |
| [Usage graphs](docs/usage-graphs.md) | A week of CPU, memory and disk history |
| [Alerts](docs/alerts.md) | Discord, email, ntfy, Telegram or a webhook when something needs attention |
| [People and roles](docs/people.md) | Viewers, operators, administrators, passwords and two-factor codes |
| [Who can open it, and HTTPS](docs/https.md) | Your own certificate, reverse proxies, turning HTTPS off |
| [Reach IBRAMENU away from home](docs/away-from-home.md) | With Tailscale or a reverse proxy, step by step |
| [Settings](docs/settings.md) | Every setting, in one table |
| [Back up and restore IBRAMENU](docs/backup.md) | From the web page or by hand, and moving to a new machine |
| [When something goes wrong](docs/troubleshooting.md) | Common problems, how to fix them, and how to report one with a diagnostics file |
| [What it does not do yet](docs/limits.md) | The honest list |
| [What is proven](docs/proven.md) | How far each feature has been tried, in the checks and on real machines |
| [How it works](docs/how-it-works.md) | Sign-in, Proxmox connections, the release key and the agent |
| [Work on IBRAMENU](docs/develop.md) | Build, test and change the code |

Recipes for apps have their own guide in [catalogue/README.md](catalogue/README.md), and
publishing a release is described in [release/README.md](release/README.md).

## Install

IBRAMENU is one small program. It needs about 35 MB of memory, and no database server. Put it on
a machine that can reach your Proxmox servers, such as a small VM or container.

With Docker:

```bash
mkdir ibramenu && cd ibramenu
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/release/compose.yaml
docker compose up -d
docker compose logs ibramenu    # shows the setup code
```

Without Docker, on Debian or Ubuntu (packages are published from the second preview on):

```bash
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/packaging/install.sh
less install.sh       # optional: read it before you run it
sudo sh install.sh
```

On a Proxmox VE node, one script creates a small container and installs IBRAMENU in it (from the
second preview on):
[On Proxmox, with one command](docs/install.md#on-proxmox-with-one-command).

[Install](docs/install.md) has the details of each, building from the code, and removing it.

## First setup

Open `https://<address of the machine>:8090`. The first time, the browser warns about the
certificate that IBRAMENU made for itself: choose **Advanced** and continue. Enter the **setup
code** from the log, choose a name and a password, and connect your first Proxmox server with the
one command the page shows. [First setup](docs/first-setup.md) walks through it.

## HTTPS

IBRAMENU encrypts its web interface by itself, with a certificate it makes at the first start.
[Who can open it, and HTTPS](docs/https.md) explains the warning your browser shows once, how to
check the certificate, how to use your own, how to run behind a reverse proxy, and how to turn
HTTPS off.

## Settings

Settings are environment variables, such as `IBRAMENU_LISTEN`. [Settings](docs/settings.md) lists
them all.

## Look after it

- **Back up** before every update: [Back up and restore IBRAMENU](docs/backup.md).
- **Update** when the page says a new version is out: [Update](docs/update.md).
- **Passwords and two-factor codes,** and what to do when one is lost:
  [People and roles](docs/people.md#your-password-and-two-factor-codes).
- **Remove it:** [Install](docs/install.md#remove-it).

## What it does not do yet

IBRAMENU 3.0 is not finished. [What it does not do yet](docs/limits.md) lists what is missing, so
that you don't have to find out the hard way. Stuck?
[When something goes wrong](docs/troubleshooting.md) lists the common problems, and how to report one.

## Licence

IBRAMENU is free software under the
[GNU General Public License, version 3 or later](https://github.com/ibracorp/ibramenu/blob/v3/LICENSE).
You may use it, change it and share it. If you share a changed version, share its code under
the same licence.

- **The parts it is built with** have licences of their own. Every copy carries them: "Licences" at
  the foot of each page opens them, `ibramenu licences` prints them, and each package holds
  `THIRD-PARTY-LICENSES.txt`.
- **The names and logos** of IBRAMENU and IBRACORP are not part of the licence. A changed version
  that you share needs a name of its own:
  [Names and logos](https://github.com/ibracorp/ibramenu/blob/main/TRADEMARKS.md).
