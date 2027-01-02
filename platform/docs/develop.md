# Work on IBRAMENU

You need Go 1.27, Node.js 26 and `make`. `make run` builds and starts it on <https://127.0.0.1:8090> (plain `http://` also works from the machine itself).

| Command | What it does |
|---|---|
| `make test` | Checks and tests the server and the web interface |
| `make build` | Builds one program, `bin/ibramenu`, with the web interface inside, and the agents in `bin/agents` |
| `./test-app.sh` | Tests the program that `make build` made, including a restart in the middle of an action |
| `go run ./internal/proxmox/proxmoxtest/fakeproxmox` | Runs a fake Proxmox server to try IBRAMENU with, and prints what to enter |
| `./test-browser.sh` | Starts the demo and opens every page in the engines of Chrome, Firefox and Safari, on a desktop in dark and light and on a phone: browser errors, the layout, the accessibility scan, moving between pages, and what a phone needs to install it. The first time, run `npm ci && npx playwright install --with-deps chromium firefox webkit` in `browser-test`. `IBRAMENU_BROWSERS=chromium` uses only one. The app icons in `web/public` are drawn by `browser-test/make-icons.mjs` |
| `./test-agent.sh` | Tests the agent and the program in disposable Debian and Ubuntu containers. Needs Docker |
| `sudo ./test-agent-machine.sh` | Runs the real install command with systemd on this machine. Only for a throwaway machine |
| `sudo IBRAMENU_THROWAWAY_MACHINE=yes go test ./internal/agent/hostexec -run RealDocker -v` | Installs an older Vaultwarden with this machine's real Docker, updates it, undoes the update and removes it. Only for a throwaway machine |
| `./test-proxmox-install.sh` | Tests `packaging/proxmox-install.sh` against stand-ins for Proxmox's commands. Changes nothing on this machine |
| `sudo ./test-installer.sh` | Installs, updates and removes IBRAMENU with `packaging/install.sh` and systemd on this machine. Only for a throwaway machine |
| `release/build-programs.sh VERSION FOLDER` | Builds the packages that people without Docker install, and puts the installers, `compose.yaml` and the checksums beside them |
| `./test-image.sh` | Builds the container image and tests it |
| `release/rehearse.sh` | Goes through a whole release with a throwaway key, and publishes nothing. Needs Docker |
| `release/test-scripts.sh` | Signs a version in a scratch copy with a throwaway key and tests the scripts that prepare a release. Needs no Docker |
| `release/rehearse-upgrade.sh` | Builds the release before and this code as images, updates from one to the other with a real agent in a container, and goes back. Needs Docker and the tags (`git fetch --tags`) |
| `go test ./docs -run Proven -update` | Writes `docs/proven.md` again after a change to `docs/proof.yaml` |
| `proxmox-trial/run.sh` | A trial: installs a real Proxmox VE in a virtual machine and lets IBRAMENU work against it. Only for a throwaway machine with KVM |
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
| `internal/credits` | Keeps the licences of the parts IBRAMENU is built with beside the programs, and checks that they still fit |
| `internal/store` | The SQLite database. To change it, add the next numbered file in `migrations`, and never edit one that was released |
| `internal/updates` | The daily look at GitHub for a newer version |
| `internal/provision` | Creates a guest and sets it up as a server that IBRAMENU manages |
| `internal/schedule` | Scheduled checks, patch windows and workflows |
| `internal/alerts` | Alerts to Discord, email, ntfy, Telegram and webhooks |
| `internal/backup` | The encrypted backup file of IBRAMENU itself, and restoring it |
| `internal/pbs` | Reads a Proxmox Backup Server. `pbstest` is a stand-in for tests |
| `internal/usage` | The week of CPU, memory and disk history behind the graphs |
| `internal/overview` | What the home page shows |
| `internal/diagnostics` | The diagnostics file for problem reports. Built from an allowed list: read its first comment before adding a field |
| `internal/webtls` | HTTPS for the web interface, and the certificate it makes for itself |
| `internal/demo` | The demo: made-up servers, and the guard that keeps it away from real ones |
| `internal/demosite` | The public demo: starts a demo for each visitor, limits them and ends them |
| `internal/server` | The API and the web interface |
| `web` | The web interface, in React and TypeScript |
| `catalogue` | The app recipes, their format and their checks. It has [a guide of its own](../catalogue/README.md) |
| `browser-test` | What `./test-browser.sh` runs: every page of the demo in a real browser |
| `packaging` | The systemd service file, and the script that installs IBRAMENU without Docker |
| `docs` | The guide. `go test ./docs` checks every link between its pages and from the program into it. `proof.yaml` is the one place that says what was tried on real machines: `proven.md` is written from it |
| `proxmox-trial` | A trial of a real Proxmox VE on GitHub's test machines. Not one of the checks yet |

**After adding, removing or updating a part that IBRAMENU is built with** (a Go module or a
package of the web interface), write the licence files again with
`go test ./internal/credits -update` and commit them. The tests fail until they fit. A part
whose licence doesn't allow it to be shared under the GPL can't go in.

## Buttons that change something

Two shared pieces in `web/src` make every action answer the same way. Use them for any new
button, so that nobody has to look for the result:

- **`Outcome`** (`Outcome.tsx`) is the short line beside the button that was pressed:
  "Restarting…" with the spinner, then "Restarted", or "Couldn't restart it: …" with the output
  behind "Show output". Put it right next to the button, not at the foot of the page. For an
  action that is over when its request is answered, `useOutcome()` gives you `run(words, action)`
  and the line. For a job that the page follows, keep the job and show
  `<Outcome outcome={outcomeOf(job, words)} />`. Keep the button on the page while its action
  runs, with `aria-disabled`, so that the keyboard stays on it.
- **`Question`** (`Question.tsx`) is the box that asks "are you sure?". It takes the focus when
  it opens, Escape says no, and when it closes the focus goes back to the button that opened it.
  Tick boxes and fields among its children arrive in `onYes`. If `onYes` returns a promise that
  fails, the message is shown in the box. Show one question per card at a time.

**Forms** check their fields the same way everywhere (`Form.tsx`). Use `Form` with `Field`, or
`CheckedForm` where a plain `<form>` would stand. A field says what is wrong under itself once
the person has left it, and every field does once the button was pressed. The form isn't sent
while something is wrong, and the first such field gets the focus. The browser's own bubbles
are off. `required` (on unless `required={false}`), `minLength`, `type="number"` with `min` and
`max`, `type="email"` and `type="url"` are checked by themselves. Give a field a `check` for a
rule of its own: `sameAs("password", "The two passwords don't match.")`, `tokenId(...)`, or a
function that answers a full sentence. A tick box that must be ticked is checked in `onSend`. A
time zone is chosen with `ZoneField`, never typed.

`Menu` (`Menu.tsx`) follows the same rule: the arrow keys, Home and End move through its
choices, and the focus returns to its button.

Please send pull requests for 3.0 to `v3`, not `main`. A change that people will see or do
something with gets a line in [CHANGELOG.md](../CHANGELOG.md) under "Not released yet", and its
page of the guide is updated in the same pull request.
[CONTRIBUTING.md](https://github.com/ibracorp/ibramenu/blob/main/CONTRIBUTING.md) has the rest.
