# IBRAMENU 3.0

The web platform that will follow the Bash menu. **It is an empty start for developers.** It cannot
manage anything yet, and there is nothing to install. To use IBRAMENU today, see the
[main page](../README.md).

3.0 is developed on the `v3` branch, so that nothing here can reach 2.x installs.

## Try it

You need Go 1.27, Node.js 24 and `make`.

```bash
cd platform
make run
```

Then open <http://127.0.0.1:8090>. Only your own computer can open it, because there is no sign-in yet.

| Setting | Default | What it does |
|---|---|---|
| `IBRAMENU_LISTEN` | `127.0.0.1:8090` | Address and port of the web interface |
| `IBRAMENU_DATA_DIR` | `data` | Folder that holds the database |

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
| `internal/store` | The SQLite database. To change it, add the next numbered file in `migrations`, and never edit one that was released |
| `internal/server` | The API and the web interface |
| `web` | The web interface, in React and TypeScript |

Please send pull requests for 3.0 to `v3`, not `main`.
