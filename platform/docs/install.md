# Install

IBRAMENU is one small program. It needs about 35 MB of memory, and no database server.

Put it on a machine that can reach your Proxmox servers, such as a small VM or container. It does
not have to run on a Proxmox node, and it is safer not to.

| Way | For whom |
|---|---|
| [With Docker](#with-docker) | You already use Docker. Nothing is built |
| [Without Docker](#without-docker) | A plain Debian or Ubuntu machine or container. One script installs a service |
| [From the code](#from-the-code) | You want what is newer than the last preview, or your own changes |

Read [the preview notes](../PREVIEW.md) first: IBRAMENU 3.0 is an early preview. Coming from the
Bash menu? See [Moving from IBRAMENU 2](moving-from-2.md).

## With Docker

```bash
mkdir ibramenu && cd ibramenu
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3/platform/release/compose.yaml
docker compose up -d
docker compose logs ibramenu    # shows the setup code
```

This runs the newest preview from the image `ghcr.io/ibracorp/ibramenu`, for Intel/AMD and ARM.
The container runs without root, without any extra rights and with a read-only system. Its data is
in the volume `ibramenu-data`. Settings go in a file named `.env` beside `compose.yaml`: see
[Settings](settings.md).

## Without Docker

For a machine with systemd, such as Debian or Ubuntu, on Intel/AMD or ARM (64-bit). It needs
`curl` or `wget`, and nothing else: no Go, no Node.js, nothing to build.

```bash
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3/platform/packaging/install.sh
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
  [How it works](how-it-works.md#release-key) shows how to check one. The agents inside are a different matter: they carry
  signatures made with a key that is never on GitHub, and Linux servers only accept those. See
  [Release key](how-it-works.md#release-key).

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

**Without Docker**, you need Go 1.27, Node.js 24 and `make` to build it, on any computer. The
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

Then delete IBRAMENU's accounts in Proxmox (`ibramenu@pve`, `ibramenu-actions@pve` and
`ibramenu-create@pve`, under Datacenter, Permissions, Users), and run
`/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` as root on each Linux server. Apps that
IBRAMENU installed keep running: they are plain Docker Compose projects.
