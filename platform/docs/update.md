# Update

## When there is a new version

Once a day, IBRAMENU reads the list of its releases from GitHub. When there is a newer version
than the one that runs, administrators see a strip under the top bar: "IBRAMENU 3.0.0-preview.3
is available", with a link to the release notes and to this page. **Hide** puts it away until the
next version comes out. Nothing is downloaded or installed by itself: you update when it suits
you, with the steps below.

- **What goes out:** one request a day to `api.github.com` for the public list of releases. It
  carries nothing about your installation: no version, no name, no identifier, no account.
  GitHub sees the address the request comes from, as it does when you pull the image.
- **Who is told:** administrators only. Someone running a preview is told about newer previews
  and the full release. Someone running a full release is only told about full releases.
- **Turn it off** with `IBRAMENU_UPDATE_CHECK=off`: in the `.env` file beside `compose.yaml`
  with Docker (if your `compose.yaml` is from before this setting existed, download it again),
  or with `sudo systemctl edit ibramenu` without Docker. See [Settings](settings.md). The
  [demo](demo.md) never asks.
- **If the machine can't reach GitHub,** nothing breaks. The log gets one line a day, and no
  notice appears. Releases are also announced on [Discord](https://discord.gg/VWAG7rZ) and on
  the [releases page](https://github.com/ibracorp/ibramenu/releases).

## If you run Watchtower

Watchtower, which IBRAMENU 2 could install, updates every container it sees, by default in the
night. It leaves IBRAMENU 3 alone: from `3.0.0-preview.3` on, the image and `compose.yaml` carry
the label `com.centurylinklabs.watchtower.enable: "false"`.

- **`3.0.0-preview.2` and older have no such label,** so Watchtower updates them by itself
  once, to a version that has it. IBRAMENU keeps a copy of the database from before that update:
  see [Before you update](#before-you-update). To stop even that one update, add the `labels`
  lines of the newest
  [`compose.yaml`](https://github.com/ibracorp/ibramenu/blob/v3/platform/release/compose.yaml)
  to yours and run `docker compose up -d`.
- **To let Watchtower update IBRAMENU anyway,** set that label to `"true"` in your
  `compose.yaml`. Updates then happen without a backup first.

## Before you update

Your data stays, and the database is updated at the next start. An older version refuses to open
a database from a newer one. So before an update changes the database, IBRAMENU keeps a copy of
it as it was, in the folder `before-update` of the data folder. It holds one copy: the next
update that changes the database replaces it.

**A backup of your own is still worth making:** [Back up and restore IBRAMENU](backup.md). That
copy sits on the same disk.

While IBRAMENU is a preview, things can change between versions: read the release notes.

## Update IBRAMENU

```bash
# Docker, from the image
cd ibramenu
docker compose pull
docker compose up -d

# Without Docker, installed with the script
sudo sh /usr/local/lib/ibramenu/install.sh

# On Proxmox, installed with one command: in the node's shell, with the container's ID
bash proxmox-install.sh --update ID

# Docker, from the code
git pull
docker compose up -d --build

# Without Docker, from the code
git pull
make build
sudo sh packaging/install.sh --from .
```

- **Docker:** to stay on one version, put `IBRAMENU_VERSION=3.0.0-preview.1` in the `.env` file.
- **Without Docker:** the script finds the newest release, checks the download, swaps the
  program and starts the service again. That takes a few seconds, and your data and your own
  settings stay. `--version` installs a certain version. If you installed by hand with an
  earlier guide (`sudo install ... bin/ibramenu`), the script takes that installation over as
  it is: download it as in [Install](install.md#without-docker) and run it.
- **On Proxmox:** the script asks first, downloads the newest release on the node, checks it,
  copies it into the container and runs the installer there. It never creates, stops or removes
  a container when updating. If the script is no longer on the node, download it again as in
  [Install](install.md#on-proxmox-with-one-command). A Proxmox snapshot of the container before
  an update is a quick way back: `pct snapshot ID before-update`.
- The foot of every page shows the version that runs.

## Then update the agents

After an update, Home and the Linux servers page say when a newer agent is ready. **Update all
agents** on the Linux servers page updates one server at a time and stops if one fails; **Update
agent** on a card updates one server. Both work on servers whose system is set to `manage`.
Agents never update by themselves. The agent only accepts a program that the project signed, and
undoes the update by itself if the new one can't reach IBRAMENU.
[Linux servers](linux-servers.md#update-the-agent) has the details.

Agents that came from a build of the code never accept a release, so the page lists them as
skipped. Replace each of them once with the command under
[Replace an agent by hand](linux-servers.md#replace-an-agent-by-hand): the server stays in the
list, and apps and Docker on it are not touched.

## Go back to the version before

If an update went wrong: stop IBRAMENU, put the copy from `before-update` in place of the
database, and start the older version. What you changed since the update is lost.

```bash
# Docker: stop it, put the copy back, then start the older version by its number
docker compose down
docker run --rm -v ibramenu-data:/data alpine sh -c \
  'cd /data && cp before-update/ibramenu.db ibramenu.db && rm -f ibramenu.db-wal ibramenu.db-shm && chown 65532:65532 ibramenu.db'
IBRAMENU_VERSION=3.0.0-preview.1 docker compose up -d

# Without Docker: stop it, put the copy back, then install the older program, which starts it
sudo systemctl stop ibramenu
cd /var/lib/ibramenu
sudo -u ibramenu cp before-update/ibramenu.db ibramenu.db
sudo rm -f ibramenu.db-wal ibramenu.db-shm
sudo sh /usr/local/lib/ibramenu/install.sh --version 3.0.0-preview.2
```

A [backup](backup.md) that you made before the update works as well: restore it into the older
version.
