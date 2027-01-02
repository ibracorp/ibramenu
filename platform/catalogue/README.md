# App catalogue

This folder holds the apps IBRAMENU 3 can install, and the checks every app must pass.

Each app is a **recipe**: a folder in [`apps/`](apps) with two files.

| File | What it is |
| --- | --- |
| `compose.yaml` | A standard Docker Compose file. It works without IBRAMENU. |
| `app.yaml` | Describes the app: what it is, what the person can choose, where it keeps data, what special access it needs, and how to tell that it works. |

A recipe holds no scripts and no other files, and IBRAMENU never runs the installers of version 2. You do not need to know Go to add an app.

> **Status:** format version 1. The apps of IBRAMENU 2 are being converted in batches. The web interface installs, updates, removes and takes over apps from this folder through the agent on a Linux server; see **Apps** in `platform/README.md`. The catalogue is built into the agent, so a new or changed recipe reaches a server with the next agent.

## Add an app

1. Copy the folder of a similar app, for example [`apps/uptime-kuma`](apps/uptime-kuma), and name the copy after your app in lower case, such as `apps/my-app`.
2. Edit `app.yaml` and `compose.yaml`.
3. Open a pull request. GitHub checks the recipe, starts the app and waits for it to answer. The problems it finds say which file and setting to fix.

To check on your own computer you need [Go](https://go.dev/dl/), and Docker for the last two commands:

```sh
cd platform/catalogue
go run ./cmd/catalogue check apps          # check every recipe
./test-live.sh my-app                      # start the app for real and wait for it

# Or try it by hand:
go run ./cmd/catalogue setup -test apps/my-app /tmp/my-app
cd /tmp/my-app && docker network create ibranet; docker compose up -d
```

## app.yaml

A complete small example is [`apps/sonarr/app.yaml`](apps/sonarr/app.yaml). An example with a database and secrets is [`apps/linkwarden/app.yaml`](apps/linkwarden/app.yaml).

```yaml
recipe: 1                       # format version
id: sonarr                      # same as the folder name
name: Sonarr
summary: Finds, downloads and organises TV series.   # one line, at most 100 characters
category: media
website: https://sonarr.tv
maintainers: [Sycotix]          # who looks after this recipe
credits: [Sycotix, DiscDuck]    # authors of the version 2 installer, if there was one
architectures: [amd64, arm64]
requires:
  memory_mb: 512                # optional
  apps: [other-app]             # optional: apps that must be installed first
  accounts:                     # optional: what the person needs outside IBRAMENU
    - A domain name managed by Cloudflare
conflicts: [other-app]          # optional: apps that cannot be installed next to this one

inputs: ...                     # what the person can choose
secrets: ...                    # passwords and keys IBRAMENU creates
storage: ...                    # where the app keeps data
files: ...                      # settings files the app needs to start; optional
web: { port: WEB_PORT, path: / }             # the link shown after installing; optional
health: { port: WEB_PORT, path: /ping, start_seconds: 90 }
access: ...                     # special access, shown before installing
first_run: { start: setup, notes: "..." }    # what the app is like straight after installing
upgrade: { backup_first: true, notes: "...", manual: true }   # notes and manual are optional
legacy: ...                     # how IBRAMENU 2 installed the app; optional
```

Categories: `media`, `downloads`, `networking`, `security`, `monitoring`, `productivity`, `databases`, `development`, `home-automation`, `infrastructure`, `games`, `other`.

### Names become values in compose.yaml

Every name under `inputs`, `secrets` and `storage` is written in capitals, and `compose.yaml` uses it as `${NAME}`. IBRAMENU writes the values to a `.env` file next to `compose.yaml`, which only root can read.

IBRAMENU also fills in these for every app:

| Name | Value |
| --- | --- |
| `TZ` | Time zone of the server |
| `PUID`, `PGID` | User and group that own the app's files |
| `HOST_ADDRESS` | Address people reach the server at |
| `SHARED_NETWORK` | Docker network shared with reverse proxies (`ibranet` in version 2) |
| `BIND_ADDRESS` | The address of the server that the app's ports listen on. Empty, the usual, for every address |

### inputs

```yaml
inputs:
  WEB_PORT:
    type: port                  # port, path, text, password, url, number, boolean or choice
    label: Web interface port   # shown on the install form
    help: Optional longer explanation.
    default: 8989               # without a default, the person must fill it in
    advanced: true              # optional: hidden until the person asks for more settings
  AUTH_URL:
    type: url
    label: Sign-in address
    default: http://${HOST_ADDRESS}:${WEB_PORT}/api/v1/auth
```

Type `password` is for a password or key that the person types, such as the login of another service. It has no default and is kept as private as a secret.

A `text` or `url` default can be built from IBRAMENU's own values and from inputs listed above it. Type `choice` needs `choices: [a, b]`. Two apps cannot have the same default port.

### secrets

```yaml
secrets:
  POSTGRES_PASSWORD:
    label: Database password
    length: 48                  # 16 to 128
    characters: hex             # hex or letters-and-digits (the default)
```

IBRAMENU creates each secret once, when the app is installed, and keeps it through upgrades and reinstalls. This replaces the `openssl` and `pwgen` lines of the old installers.

### storage

```yaml
storage:
  CONFIG_DIR:
    label: Settings and database
    folder: ./config            # a folder inside the app's own folder
    backup: true                # must be said: does this belong in a backup?
  CACHE:
    label: Thumbnails
    volume: cache               # or a Docker volume named in compose.yaml
    backup: false
```

Prefer folders. They are easy to find, back up and move. IBRAMENU creates each folder before the app starts, owned by the user and group in `PUID` and `PGID`, so an app that does not run as root can write to it.

### files

Some apps do not start without a settings file. A recipe can carry one:

```yaml
files:
  - storage: CONFIG_DIR         # a folder listed under storage
    path: application.yml       # the file's place inside that folder
    content: |
      komga:
        eventListener:
          enabled: true
```

IBRAMENU writes the file when the app is installed, and never replaces a file that is already there, so nobody's changes are lost. A file cannot be a script.

`${NAME}` in the content is replaced by the value of that input, secret or built-in value. Prefer passing values through `compose.yaml`, and use this only where the app reads them from a file, as SWAG does with its Cloudflare token. A file that receives a password or secret can be read by its owner only. Write `$${NAME}` where the app itself must see `${NAME}`.

### conflicts and requires.accounts

Some apps cannot share a server: Traefik, SWAG and Nginx Proxy Manager each want ports 80 and 443. Each of them lists the others under `conflicts`. IBRAMENU then offers them as "pick one", and the rule that two recipes may not share a default port does not apply between them. Listing an app on one side is enough, but listing it on both reads better.

`requires.accounts` says in plain words what the person must have before the app can work, such as a domain or a token from another service. IBRAMENU shows the list before installing. GitHub cannot have these things, so for such an app the automatic check sets it up and checks its `compose.yaml` but does not start it. Say in the pull request how you tested it yourself.

### access

Anything that lets an app reach beyond its own container must be listed, with a reason. The person sees the list before installing.

```yaml
access:
  - type: docker-socket
    reason: Dozzle reads the logs of the other containers through Docker.
```

| Type | Meaning | In compose.yaml |
| --- | --- | --- |
| `docker-socket` | Controls Docker on the server, which equals full control of the server | mounts `/var/run/docker.sock` |
| `host-network` | Uses the server's network directly | `network_mode: host` |
| `privileged` | Almost no separation from the server | `privileged: true` |
| `capability` + `value: NET_ADMIN` | One extra kernel permission | `cap_add` |
| `device` + `value: /dev/dri` | A device of the server | `devices` |
| `host-path` + `value: /etc/localtime` | A fixed file or folder of the server | a volume with that source |

The checks fail when `compose.yaml` uses access that is not listed, and also when access is listed that it does not use.

### first_run and upgrade

`first_run` is about the first minutes of a new install. People see it on the install form, and it stays on the app's tile under **First steps**.

```yaml
first_run:
  start: setup
  notes: >-
    The first account you register in the browser becomes the administrator,
    so open Gitea straight after installing.
```

`start` says what someone who reaches the new app finds, before its owner has set it up. An app that opens a port, or uses the server's network, must say it. The warning about a server with a public address is built from it.

| `start` | The app, when it is new |
| --- | --- |
| `open` | Has no sign-in: whoever reaches it can use it |
| `setup` | Hands the administrator account, or the first-time setup, to the first visitor |
| `password` | Starts with a password that anyone can look up |
| `signup` | Lets every visitor create an account |
| `own` | Has its own sign-in from the first start, or is made to face the internet |

`notes` are the first steps, in one to three sentences: a starting password to change, a setting to turn on, where to read a password that was generated on the server. Without notes, people are told in general words what `start` means, so leave them out when there is nothing more to say.

`upgrade.notes` are shown before an update, and are only about moving to a newer version. `upgrade.manual: true` marks an app whose updates a person must start, because there is something to read or do first, as with an app that must be upgraded one major version at a time. Scheduled app updates leave such an app alone and say so in their report. It needs `notes`.

### What counts as an update

An installed app has an update when the recipe **runs something else** than the one it was installed from: another `compose.yaml` (comments and layout aside), or another input, secret, storage folder, settings file, `web`, `health` or kind of `access`. Names, labels, help, reasons and notes, credits, `architectures`, `requires`, `conflicts` and `legacy` don't count. So correcting a word in a recipe doesn't offer anybody an update, and doesn't stop anybody's app.

An update that keeps every image as it is saves a restore point of the settings and does not copy the app's data.

### health

The address that answers when the app works: IBRAMENU asks `http://server:port/path` and accepts any answer from 200 to 399. `start_seconds` is how long the first start may take.

Two special cases:

- An app without a web address, such as [`apps/dockerproxy`](apps/dockerproxy), writes `health: { running: true }` and leaves out `web`. It counts as working while its containers keep running.
- An app with `host-network` access, such as [`apps/plex`](apps/plex), publishes no ports. It gives the port as a number under `web` and `health`, for example `port: 32400`.

## compose.yaml

Write a normal Compose file, within these rules. They keep installs repeatable and stop a recipe from taking more of the server than it declares.

- `name:` is the recipe's id. The app then keeps its identity wherever its folder is.
- Every image has a version, and not `latest`. A tag that moves within one major version, such as `postgres:16`, is fine.
- `container_name` is the id, or starts with the id and a dash.
- `restart` is `unless-stopped` or `always`.
- Published ports are written `"${BIND_ADDRESS}:${WEB_PORT}:8989"`, with an input of type `port`. `${BIND_ADDRESS}` lets the person choose which address of the server the port listens on. An app that must know its own port, as a torrent client does, writes the input on both sides: `"${BIND_ADDRESS}:${TORRENT_PORT}:${TORRENT_PORT}/udp"`.
- A volume's source is `${NAME}` for a folder under `storage` or an input of type `path`, or a volume listed under `storage`. Fixed paths of the server need `access`.
- Only `${NAME}` is supported, with a name from `app.yaml`. Defaults belong in `app.yaml`. Write `$$` for a real dollar sign.
- To be reachable by a reverse proxy, join the shared network:

  ```yaml
  networks:
    shared:
      name: "${SHARED_NETWORK}"
      external: true
  ```

- Services may use these settings: `image`, `container_name`, `hostname`, `command`, `entrypoint`, `environment`, `ports`, `expose`, `volumes`, `tmpfs`, `networks`, `network_mode`, `depends_on`, `restart`, `healthcheck`, `labels`, `user`, `working_dir`, `init`, `read_only`, `shm_size`, `stop_grace_period`, `cap_add`, `cap_drop`, `devices`, `privileged`.

Everything else is refused, for example `build`, `env_file`, `include`, `pid`, `security_opt` and `sysctls`. If an app has a real need for another setting, propose adding it to the list in [`compose.go`](compose.go), with its `access` type if it widens what the app can reach.

## Taking over an app that IBRAMENU 2 installed

The optional `legacy` part says how version 2 installed the app. With it, IBRAMENU 3 can take over an existing install and leave its data where it is.

```yaml
legacy:
  folder: /opt/appdata/Linkwarden       # where version 2 put the app
  storage:                              # where version 2 kept each storage
    DATA_DIR: ./data                    # . means the app's folder itself
    DATABASE_DIR: ./pgdata
  values:                               # values to keep instead of the defaults
    WEB_PORT: { env: PORTE }            # a name in the old .env file
    POSTGRES_PASSWORD: { env: POSTGRES_PASSWORD }
    ADMIN_TOKEN: { compose_env: ADMIN_TOKEN }   # a name under environment in the old compose.yaml
    POSTGRES_VERSION: { image_tag: postgres }   # the version of a service in the old compose.yaml
  notes: Anything the person should know before taking the app over.
```

Every storage and every secret must be located. A new database password, for example, would lock the app out of its own database.

How taking over works (`internal/agent/apps`):

1. The agent finds the old folder and shows the app as "installed by IBRAMENU 2". Nothing changes yet.
2. If the person chooses to take it over, the agent reads the old `.env` and `compose.yaml` as text, never runs them, and shows what will change: the values it keeps, the folders, and any change of version. It also keeps the old shared network and the user, group and time zone that version 2 saved.
3. It saves the old files in `/var/lib/ibramenu-apps/<app>/version-2/`, writes the new files, downloads the images, removes the old containers and starts the app with the storage names pointing at the old data. Data is not moved or copied.
4. If the app does not pass its health check, the agent puts the old files back and starts the old containers again from the saved copy.

Folders outside the app's own folder that the old Compose file mounted are not mapped to inputs automatically; the person fills those in and compares them in the check.

This has run with real Docker for Vaultwarden, both ways. The other recipes with a `legacy` part have only passed the format's checks.

## What the checks cover

- [`check.go`](check.go): `app.yaml`. [`compose.go`](compose.go): `compose.yaml` against `app.yaml`. [`catalogue_test.go`](catalogue_test.go) has one test for each mistake the checks must catch.
- [`test-live.sh`](test-live.sh) starts each app with real Docker and waits for its health address. GitHub runs it on every pull request that touches this folder.
- The same Go code will load recipes inside IBRAMENU, so an app that passes here is read the same way when it is installed.

## Not in version 1

These are left out until an app needs them, so that the format stays small. `recipe: 1` lets a later version add them.

- Questions that depend on other apps, such as connecting an app to the reverse proxy that is installed.
- Health checks beyond "an address answers" and "the containers keep running".
- Changes to the server itself, such as turning off a service that uses the same port.
- Apps installed without Docker.
