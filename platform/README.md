# IBRAMENU 3.0

The web platform that will follow the Bash menu. **It is an early start for developers.** You can
create an account, sign in, connect Proxmox VE servers and see their nodes, virtual machines,
containers and storage. It cannot change anything on them, and there is nothing to install yet. To use IBRAMENU today, see the
[main page](../README.md).

3.0 is developed on the `v3` branch, so that nothing here can reach 2.x installs.

## Try it

You need Go 1.27, Node.js 24 and `make`.

```bash
cd platform
make run
```

Then open <http://127.0.0.1:8090> and enter the setup code that is in the output. The code makes sure
that nobody else can claim your new installation. A new one is made at every start until there is an
account.

Only your own computer can open it by default. IBRAMENU has no HTTPS of its own, so put a reverse proxy
with HTTPS in front of it before you let other computers connect.

| Setting | Default | What it does |
|---|---|---|
| `IBRAMENU_LISTEN` | `127.0.0.1:8090` | Address and port of the web interface |
| `IBRAMENU_DATA_DIR` | `data` | Folder that holds the database |
| `IBRAMENU_KEY_FILE` | `secret.key` in the data folder | Key that encrypts saved API tokens. Keep it elsewhere if copies of the data folder must not contain it |

Forgot your password? This shows a new one and signs you out everywhere. Use the same
`IBRAMENU_DATA_DIR` as the server:

```bash
./bin/ibramenu reset-password
```

## How sign-in works

- Passwords are saved as Argon2id hashes, and sessions as SHA-256 hashes. A session lasts seven days.
- After five wrong attempts, an address waits a minute, and then longer each time, up to 15 minutes.
  Behind a reverse proxy, everyone shares one address, so one person's wrong attempts make others wait too.
- The API is closed by default. New routes go in `private` in `internal/server/server.go`.
- Two-factor codes come later.

## How Proxmox connections work

- IBRAMENU reads Proxmox through its API with an API token. It only reads for now, so the token needs
  no more than the `PVEAuditor` role. The page shows the commands that create such a token.
- A token that can do more than read is only accepted after a warning that lists what it can do.
- Proxmox makes its own certificate. You confirm its fingerprint once, and from then on IBRAMENU only
  talks to a server with exactly that certificate. The token is never sent before that check.
- The secret of a token is encrypted with the key file, and never shown again. Back up the key file
  together with the database: without it, connections have to be added again.
- The overview comes from one request to Proxmox (`/cluster/resources`) for each server, repeated
  every 30 seconds while the page is visible. Nothing from it is saved.
- The `audit_log` table records who signed in, and who connected or removed a server.

## Work on it

| Command | What it does |
|---|---|
| `make test` | Checks and tests the server and the web interface |
| `make build` | Builds one program, `bin/ibramenu`, with the web interface inside |
| `./test-app.sh` | Tests the program that `make build` made |
| `cd web && npm run dev` | Shows changes to the web interface at once. Keep `./bin/ibramenu` running beside it |

| Folder | What is in it |
|---|---|
| `cmd/ibramenu` | Starts and stops the server |
| `internal/config` | Settings needed at start-up |
| `internal/auth` | First setup, passwords and sessions |
| `internal/secrets` | Encrypts API tokens with the key file |
| `internal/proxmox` | Connections to Proxmox VE servers. `proxmoxtest` is a fake server for tests |
| `internal/store` | The SQLite database. To change it, add the next numbered file in `migrations`, and never edit one that was released |
| `internal/server` | The API and the web interface |
| `web` | The web interface, in React and TypeScript |

Please send pull requests for 3.0 to `v3`, not `main`.
