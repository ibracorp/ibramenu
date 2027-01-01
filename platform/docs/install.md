# Install

IBRAMENU is one small program. It needs about 35 MB of memory, and no database server.

Put it on a machine that can reach your Proxmox servers, such as a small VM or container. It does
not have to run on a Proxmox node, and it is safer not to.

| Way | For whom |
|---|---|
| [With Docker](#with-docker) | You already use Docker. Nothing is built |
| [Without Docker](#without-docker) | A plain Debian or Ubuntu machine or container. One script installs a service |
| [On Proxmox, with one command](#on-proxmox-with-one-command) | You have a Proxmox VE node and nothing else yet. One script creates a small container and installs IBRAMENU in it |
| [From the code](#from-the-code) | You want what is newer than the last preview, or your own changes |

Read [the preview notes](../PREVIEW.md) first: IBRAMENU 3.0 is an early preview. Coming from the
Bash menu? See [Moving from IBRAMENU 2](moving-from-2.md).

## With Docker

```bash
mkdir ibramenu && cd ibramenu
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/release/compose.yaml
docker compose up -d
docker compose logs ibramenu    # shows the setup code
```

The commands on this page download from a published version, never from code that is still
changing. This runs the newest preview from the image `ghcr.io/ibracorp/ibramenu`, for Intel/AMD and ARM.
The container runs without root, without any extra rights and with a read-only system. Its data is
in the volume `ibramenu-data`. Settings go in a file named `.env` beside `compose.yaml`: see
[Settings](settings.md).

## Without Docker

For a machine with systemd, such as Debian or Ubuntu, on Intel/AMD or ARM (64-bit). It needs
`curl` or `wget`, and nothing else: no Go, no Node.js, nothing to build.

```bash
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/packaging/install.sh
less install.sh       # optional: read it before you run it
sudo sh install.sh
```

The script downloads the package of the newest release for your processor from the project's
[releases](https://github.com/ibracorp/ibramenu/releases), checks it against the checksums
published beside it, installs it as a service and shows the setup code. Packages are published
from the second preview on. For `3.0.0-preview.1` there is none: use Docker, or build
[from the code](#from-the-code).

What it puts on the machine:

| Where | What |
|---|---|
| `/usr/local/bin/ibramenu` | The program, with the web interface inside |
| `/usr/local/lib/ibramenu/agents/` | The agents that your Linux servers download from IBRAMENU |
| `/usr/local/lib/ibramenu/install.sh` | The script itself, for updating and removing later |
| `/etc/systemd/system/ibramenu.service` | The service |
| `/var/lib/ibramenu/` | The data: the database and the key. Only the `ibramenu` user can open it |

The service runs as its own user, `ibramenu`, which has no rights on the machine and can't sign
in. It can write to its data folder and nowhere else.

- **Another version:** `sudo sh install.sh --version 3.0.0-preview.2`.
- **No internet on that machine:** download the package (`ibramenu-VERSION-linux-amd64.tar.gz` or
  `-arm64`) from the release page on another computer, copy it over, unpack it with
  `tar -xzf`, and run `sudo sh install.sh --from .` inside the unpacked folder.
- **Settings** such as the port go in with `sudo systemctl edit ibramenu`, as lines like
  `Environment=IBRAMENU_LISTEN=127.0.0.1:8090` under `[Service]`, followed by
  `sudo systemctl restart ibramenu`. An update keeps them. See [Settings](settings.md).
- **In a Proxmox container (LXC):** the service is locked down with systemd's protections, which
  need **Nesting** in an unprivileged container. Proxmox turns it on for containers you create
  in its web interface. If the service does not start, the script says so: tick Nesting under
  the container's Options, Features, restart the container and run the script again. This has
  not been tried on a real Proxmox container yet, so tell us how it goes.
- **How the download is protected:** it comes from GitHub over HTTPS, and the script refuses a
  package that doesn't match the published checksum. That guards against a damaged or swapped
  file on the way. Like the container image, it does not protect against someone who has taken
  over the project's GitHub account. From the preview after `3.0.0-preview.1`, each package
  also has a statement signed by GitHub that says which build made it:
  [How it works](how-it-works.md#release-key) shows how to check one. From `3.0.0-preview.3` on,
  `install.sh`, `proxmox-install.sh` and `compose.yaml` are attached to each release too, and
  listed in its `SHA256SUMS`. The agents inside are a different matter: they carry
  signatures made with a key that is never on GitHub, and Linux servers only accept those. See
  [Release key](how-it-works.md#release-key).

## On Proxmox, with one command

For a Proxmox VE 9 node. In the node's shell (select the node in Proxmox, then **Shell**), as root:

```bash
wget https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/packaging/proxmox-install.sh
less proxmox-install.sh       # read it before you run it: it is short, and it runs as root on your node
bash proxmox-install.sh
```

It first shows what it is about to create and asks. Nothing is changed before you answer `y`:

```text
This creates one new container on this node and installs IBRAMENU in it:

  ID and name    105, ibramenu
  Size           1 core, 512 MB memory, 4 GB disk on "local-lvm"
  Network        vmbr0, address from DHCP
  System         Debian 13, downloaded from Proxmox to "local" (about 130 MB) and kept there
  IBRAMENU       version 3.0.0-preview.2, from github.com/ibracorp/ibramenu/releases, checked against its checksum
  Also           unprivileged, with nesting, starts when the node starts, no root password

No other guest is changed. If a step fails, the new container is removed again.
Create it now? [y/N]
```

Then it downloads the IBRAMENU package and checks it against its published checksum, creates the
container, and runs the same installer inside it as [Without Docker](#without-docker). At the end
it shows the address to open and the setup code. This takes about a minute.

> **Only its plan has been tried on a real Proxmox node.** There the script chose the ID, the
> storage and the network correctly and stopped before creating anything. The rest has only run
> against stand-ins for Proxmox's commands. It needs a release with a package, which
> `3.0.0-preview.1` doesn't have: use `3.0.0-preview.2` or newer.

- **Your own choices:** `--id 120`, `--storage NAME`, `--bridge vmbr1`, `--hostname NAME`,
  `--version 3.0.0-preview.2`. `bash proxmox-install.sh --help` lists them all.
- **Where the Debian template goes:** a storage that has it already is used as it is. Otherwise
  it is downloaded to `local`, or to the first storage that holds templates when there is no
  `local`. `--template-storage NAME` chooses another.
- **No DHCP on that network:** give it a fixed address, such as
  `--address 192.168.1.50/24 --gateway 192.168.1.1`.
- **What it leaves alone:** every guest that exists. The ID must be free. If a step fails, it
  removes only the container that this run created, which it recognises by a mark in the
  container's notes. `--keep` keeps that container instead, to look at what went wrong.
- **What stays on the node:** the container, and Proxmox's Debian 13 template if it was not there
  before. Nothing is installed on the node itself, and no account or token is created.
  [First setup](first-setup.md) connects IBRAMENU to Proxmox afterwards, with read-only access
  to start with.
- **Get a shell inside the container:** `pct enter ID` on the node. Its root account has no
  password, so nobody can sign in to it over the network or on its console.
- **Keep Debian in the container up to date:** `pct exec ID -- sh -c 'apt update && apt -y full-upgrade'`.
- **A node without internet:** download `ibramenu-VERSION-linux-amd64.tar.gz` from the release
  page on another computer, copy it to the node and add `--package FILE`. The Debian 13 template
  must be on the node already. A package you bring yourself is not checked.
- **How the download is protected:** as [Without Docker](#without-docker): HTTPS and the published
  checksum for the package, and Proxmox's own check for the template. The script itself comes
  from GitHub over HTTPS and nothing checks it but you, which is why the steps above have you
  read it first.

## From the code

To try what is newer than the last preview, or your own changes.

**With Docker**, build the image yourself:

```bash
git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
docker compose up -d --build
docker compose logs ibramenu    # shows the setup code
```

Its data is in the volume `platform_ibramenu-data`. [The preview notes](../PREVIEW.md) say how to
move from this to the image and keep that data.

**Without Docker**, you need Go 1.27, Node.js 26 and `make` to build it, on any computer. The
server itself only needs the finished program. The same script installs what you built:

```bash
git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
make build
sudo sh packaging/install.sh --from .
```

Agents from your own build never update themselves, because they are not signed with the
project's key: see [Update](update.md).

## Then

Open `https://<address of the machine>:8090` and carry on with [First setup](first-setup.md).

## Remove it

With Docker:

```bash
cd ibramenu
docker compose down
docker volume rm ibramenu-data     # deletes your account, connections and history
```

Without Docker:

```bash
sudo sh /usr/local/lib/ibramenu/install.sh --uninstall                 # keeps the data in /var/lib/ibramenu
sudo sh /usr/local/lib/ibramenu/install.sh --uninstall --delete-data   # deletes your account, connections and history too
```

On Proxmox, installed with one command (the ID is the container's):

```bash
pct stop ID && pct destroy ID      # deletes the container with your account, connections and history
```

To keep your data, [download a backup](backup.md) first. The Debian 13 template stays on the
node: delete it under the storage's **CT Templates** if you don't want it.

Then delete IBRAMENU's accounts in Proxmox (`ibramenu@pve`, `ibramenu-actions@pve` and
`ibramenu-create@pve`, under Datacenter, Permissions, Users), and run
`/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` as root on each Linux server. Apps that
IBRAMENU installed keep running: they are plain Docker Compose projects.
