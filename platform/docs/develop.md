# Work on IBRAMENU

You need Go 1.27, Node.js 24 and `make`. `make run` builds and starts it on <https://127.0.0.1:8090> (plain `http://` also works from the machine itself).

| Command | What it does |
|---|---|
| `make test` | Checks and tests the server and the web interface |
| `make build` | Builds one program, `bin/ibramenu`, with the web interface inside, and the agents in `bin/agents` |
| `./test-app.sh` | Tests the program that `make build` made, including a restart in the middle of an action |
| `go run ./internal/proxmox/proxmoxtest/fakeproxmox` | Runs a fake Proxmox server to try IBRAMENU with, and prints what to enter |
| `./test-browser.sh` | Starts the demo and opens every page in a real browser, on a desktop in dark and light and on a phone: browser errors, the layout, the accessibility scan, and moving between pages. The first time, run `npm ci && npx playwright install chromium` in `browser-test` |
| `./test-agent.sh` | Tests the agent and the program in disposable Debian and Ubuntu containers. Needs Docker |
| `sudo ./test-agent-machine.sh` | Runs the real install command with systemd on this machine. Only for a throwaway machine |
| `sudo ./test-installer.sh` | Installs, updates and removes IBRAMENU with `packaging/install.sh` and systemd on this machine. Only for a throwaway machine |
| `release/build-programs.sh VERSION FOLDER` | Builds the packages that people without Docker install |
| `./test-image.sh` | Builds the container image and tests it |
| `release/rehearse.sh` | Goes through a whole release with a throwaway key, and publishes nothing. Needs Docker |
| `cd web && npm run dev` | Shows changes to the web interface at once. Keep `./bin/ibramenu` running beside it |

| Folder | What is in it |
|---|---|
| `cmd/ibramenu` | Starts and stops the server. Also `reset-password`, `healthcheck` and `version` |
| `internal/config` | Settings needed at start-up |
| `internal/auth` | First setup, passwords, two-factor codes and sessions |
| `internal/secrets` | Encrypts API tokens and two-factor secrets with the key file |
| `internal/proxmox` | Connections to Proxmox VE servers. `proxmoxtest` is a fake server for tests |
| `cmd/ibramenu-agent` | The agent for Linux servers |
| `cmd/ibramenu-release` | Makes the release key, signs agent programs and checks the signatures. Not part of an installed IBRAMENU |
| `release` | How a release is made: the agent build, the signatures, the packages, and the compose file for the image |
| `internal/agent` | What the agent is made of: the fixed list of operations (`ops`), the policy file, keys, and its two halves |
| `internal/hosts` | The list of Linux servers, the port their agents call, and the install script |
| `internal/store` | The SQLite database. To change it, add the next numbered file in `migrations`, and never edit one that was released |
| `internal/updates` | The daily look at GitHub for a newer version |
| `internal/server` | The API and the web interface |
| `web` | The web interface, in React and TypeScript |
| `packaging` | The systemd service file, and the script that installs IBRAMENU without Docker |
| `docs` | The guide. `go test ./docs` checks every link between its pages and from the program into it |

Please send pull requests for 3.0 to `v3`, not `main`. A change that people will see or do
something with gets a line in [CHANGELOG.md](../CHANGELOG.md) under "Not released yet", and its
page of the guide is updated in the same pull request.
[CONTRIBUTING.md](https://github.com/ibracorp/ibramenu/blob/main/CONTRIBUTING.md) has the rest.
