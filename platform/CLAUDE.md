# Working on IBRAMENU 3 with Claude

Read [the page at the top of the repository](../CLAUDE.md) first. This one is about `platform/`.
[docs/develop.md](docs/develop.md) lists every command and folder, and
[docs/how-it-works.md](docs/how-it-works.md) explains sign-in, Proxmox connections and the agent.

## Commands

Go 1.27 (the exact version in `go.mod`), Node.js 26 and `make`. Run them in `platform/`.

| Command | What it does |
|---|---|
| `make test` | gofmt, `go vet`, all Go tests, then lint and tests of the web interface |
| `go test ./internal/server -run NAME` | One Go test |
| `cd web && npx vitest run src/FILE.test.tsx` | One web test file |
| `make build` | `bin/ibramenu` with the web interface inside, and the agents |
| `./test-app.sh` | Tests the built program |
| `./bin/ibramenu demo` | The real server with made-up machines, to look at a change |
| `./test-browser.sh` | Opens every page of the demo in a real browser |
| `go test ./docs` | Checks every link in the guide and from the code into the guide |
| `cd catalogue && go run ./cmd/catalogue check apps` | Checks every app recipe |

`test-agent.sh`, `test-agent-machine.sh`, `test-installer.sh`, `test-image.sh`,
`release/rehearse.sh` and `release/rehearse-upgrade.sh` need Docker or systemd and run on GitHub.
`release/test-scripts.sh` needs only Go and git. After a failure, run only what
failed again.

## How it is built

One Go program (`cmd/ibramenu`) serves the API and the React interface (`web/`) and keeps
everything in one SQLite file (`internal/store`). Proxmox is reached through its API with tokens
that start read-only. Linux servers run a small agent (`cmd/ibramenu-agent`) that connects to
IBRAMENU, only does a fixed list of operations, and obeys a policy file on its own server. Apps
are recipes in `catalogue/apps`: an `app.yaml` and a normal `compose.yaml`.

## Every change

- **Changelog.** A change people see gets a line under "Not released yet" in
  [CHANGELOG.md](CHANGELOG.md), in words a user would understand.
- **Guide.** Update the page of the subject in `docs/` in the same pull request. `README.md`
  here is only an overview: keep its headings "Install", "First setup", "HTTPS", "Settings",
  "Look after it" and "What it does not do yet", because the first preview links to them. What
  is missing goes in `docs/limits.md`.
- **What was tried on real machines** is written in one place, `docs/proof.yaml`, and never in
  a sentence on another page: `go test ./docs` fails on one. A test that was gone through with
  no fault reported is `run`, not `worked`: silence is not a pass. After a change run
  `go test ./docs -run Proven -update`, which writes `docs/proven.md`.
- **Links from code into the guide** are written
  `https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/PAGE.md#heading`.
- **Download commands in the guide** (`install.sh`, `proxmox-install.sh`, `compose.yaml`) name
  one published version, never the `v3` branch. `go test ./docs` checks it, and
  `release/name-in-guide.sh VERSION` moves them on after a release.
- **GitHub's checks** end in one job, "Platform checks", which is the one a merge waits for. A
  new job in `.github/workflows/platform.yml` must be added to its `needs`.
- **A new setting** goes into `compose.yaml`, `release/compose.yaml` (GitHub compares the two)
  and `docs/settings.md`.
- **Database.** Add the next numbered file in `internal/store/migrations`. Never edit one that
  was released. Two open pull requests must not use the same number, and they merge in number
  order, so look at the open pull requests before choosing one.
- **A new API route** is added with `s.route(private, auth.Viewer|Operator|Admin, "METHOD /path", handler)`
  in `internal/server`, never `private.HandleFunc`. A route that changes something for viewers
  or operators is also listed in `internal/server/roles_test.go`.
- **Demo.** A new route that could reach a real machine or send something out is added to
  `refusals` in `internal/demo/demo.go`.
- **Dependencies.** Add none without a strong reason, in Go or in the web interface. When one is
  added, removed or its licence text changes, `go test ./internal/credits` fails: run it with
  `-update` and commit the files it writes. Licence wording is "GPL-3.0-or-later" everywhere.

## The web interface

- Text follows the house style: contractions, "Couldn't read ...", "reboot" for a server and
  "restart" for services and containers, "pending updates", "privileges" for Proxmox tokens.
  Tests and the test scripts quote messages, so change a text and its quotes together.
- Show a control only when the role allows it: `const can = useCan()` from `src/Role.tsx`, then
  `can.operate` or `can.admin`. A page must not call a route its role can't use.
- A new page goes into `sections` in `src/App.tsx`, as a menu entry or a tab.
- A list page uses `PageHead` with its add button beside the heading. A section with a list uses
  `.section-head`. The add form never goes under the list.
- A button that changes something says how it went with `Outcome` (`src/Outcome.tsx`), right
  beside itself, and stays on the page with `aria-disabled` while its action runs. A yes-or-no
  question, also one that asks for the password, is a `Question` (`src/Question.tsx`): never a
  `div` with the class `confirm ask`.
  [docs/develop.md](docs/develop.md#buttons-that-change-something) shows both.
- A form is a `Form` or a `CheckedForm` with `Field`s (`src/Form.tsx`), which checks its fields
  before it is sent. A field's own rule is its `check`. A time zone is a `ZoneField`. A tick box
  that must be ticked is checked in `onSend`, because the browser's own checks are off.
- A list that can grow long gets `TableTools` (search and filters). A table needs a `thead` and
  `th scope="row"` for the row's name, so that it turns into cards on a phone.
- The look is in `src/style.css`, whose first comment lists the shared pieces. The content
  security policy blocks `style=` attributes. No web fonts.
- Look at every changed page before calling it done: at 390, 1280, 1920 and about 3400 pixels
  wide, dark and light, in the demo and on an empty install, with long names.

## Traps

- `npm run build` deletes `web/dist/.gitkeep`. `make build` puts it back: don't commit it away.
- Shell scripts inside Go strings (`internal/provision/setup.go`): no apostrophes.
- A recipe has two fingerprints (`catalogue/fingerprint.go`). `Fingerprint` is every byte:
  changing a recipe in any way makes connected agents report a different catalogue until they
  update, so recipes change only together with an agent release. `RunFingerprint` is what the
  recipe runs, and only a change to that offers people an update. A new field of `app.yaml`
  that changes what is written to a server must be added to it.
- A recipe that opens a port says how it starts under `first_run.start` in its `app.yaml` (no
  sign-in, first visitor becomes the administrator, a known password). The install form's
  warning about a public address is built from it, and the recipe checks fail without it.
  Notes about the first start go under `first_run.notes`, never under `upgrade.notes`.
- A published port is written `"${BIND_ADDRESS}:${WEB_PORT}:8989"`. An empty `BIND_ADDRESS`
  must keep meaning every address: Compose then reads the line as it read `"${WEB_PORT}:8989"`.
- In the agent, a program that must not be stopped halfway (the package manager) is started
  with `e.apart`, never `e.Run`: it then runs as a systemd service of its own and outlives a
  restart of the agent. Only `test-agent-machine.sh` on GitHub runs that for real.
- `/var/lib/ibramenu-agent` belongs to the agent's unprivileged user. A command that runs as
  root never writes, reads or chowns a file there by its name alone, because that user could
  have put a link in its place: use `trust.WriteOwned`, `trust.GiveFile` and `trust.ReadPlain`.
- What an agent says in each call (`hello` in `internal/agent/link`) is read by servers of every
  age, and servers hear agents of every age: only add fields, and treat a missing one as "an
  agent from before".
- The agents must build to the same bytes everywhere (`release/build-agents.sh`). A release is
  built from the commit named in `release/signatures/VERSION/commit`, so `v3` may move on after
  signing. Signatures without that file (the older way) go stale when agent code changes.
- A release is drafted before it is published (`release/README.md`). Never make a `v3.*` tag,
  a release or an image name by hand or from a workflow: the owner's press on Publish does it.
- In a web test, a click right after `findBy...` can come before the page listens:
  put `await act(async () => {})` before it. A test that renders twice resets the address between.
- The spinner comes from the class `working`, beside `role="status"`, and only while something
  is being fetched or done. A message about something that has finished ("Saved", "Test sent")
  has the role without the class. `src/style.test.ts` checks both ways.
- A comment directly inside a JSX fragment must be `{/* */}`, or it is shown as text.
- A web test runs in a window 1024 pixels wide, which counts as a phone (`useNarrow`). A test
  about the order of a wide page stubs `matchMedia`.
- A new kind of alert is added in seven places: its name in `internal/alerts/more.go`,
  `AllEvents`, `pages` in `settings.go`, `AlertEvent` in `web/src/api.ts`, `eventWords` in
  `AlertsPage.tsx` with the lists in its test, `docs/alerts.md`, and a migration that adds it to
  the places that were told about everything.
