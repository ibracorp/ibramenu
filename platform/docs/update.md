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

## Before you update

**Make a backup first:** [Back up and restore IBRAMENU](backup.md). Your data stays, and the
database is updated at the next start. An older version refuses to open a database from a newer
one, so the backup is your way back.

While IBRAMENU is a preview, things can change between versions: read the release notes.

## Update IBRAMENU

```bash
# Docker, from the image
cd ibramenu
docker compose pull
docker compose up -d

# Without Docker, installed with the script
sudo sh /usr/local/lib/ibramenu/install.sh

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
- The foot of every page shows the version that runs.

## Then update the agents

After an update, the card of a Linux server says when a newer agent is ready for it. **Update the
agent** works on servers whose system is set to `manage`. The agent only accepts a program that
the project signed, and undoes the update by itself if the new one can't reach IBRAMENU.
[Linux servers](linux-servers.md#update-the-agent) has the details.

Agents that came from a build of the code are not signed, so they never update themselves. To
get an agent that does, remove the server once and add it again: run
`/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall` on it as root, then use **Show the
command** on the Linux servers page. Apps and Docker on that server are not touched by this.

## Go back to the version before

Put the older program back (Docker: `IBRAMENU_VERSION=...` in `.env`; without Docker:
`--version`), and restore the backup you made before the update, because the older version can't
open the newer database. [Back up and restore IBRAMENU](backup.md) says how.
