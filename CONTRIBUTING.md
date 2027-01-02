# Contributing to IBRAMENU

Thank you for wanting to help. You do not need to be a developer: a clear bug report, an app
request or a correction to the guide is as welcome as code.

IBRAMENU is free and open source under the [GPL-3.0-or-later](LICENSE): version 3 of the GPL or
any later version. What you contribute is published under the same licence. The names and logos
have [rules of their own](TRADEMARKS.md).

## Two versions, two branches

| | IBRAMENU 2 | IBRAMENU 3 |
|---|---|---|
| What it is | The menu in your terminal, in Bash | The web interface, in Go and React. Early preview |
| Branch for pull requests | `main` | `v3` |
| Where the code is | The top folder and `MenuOptions/` | `platform/` on the `v3` branch |
| What it gets | Security and reliability fixes | New features |

Choosing the right branch is the one thing that is easy to get wrong: a pull request for 3.0
against `main` can't be merged.

## Report a bug, or ask for something

[Open an issue](https://github.com/ibracorp/ibramenu/issues/new/choose) and pick the form that
fits. The forms ask for what is needed to help you, such as the version and what you expected.

- **A security problem** does not go in an issue. See [SECURITY.md](SECURITY.md).
- **A question,** or an idea you want to talk through first, is quicker on
  [Discord](https://discord.gg/VWAG7rZ).
- Look through logs before you post them, and take out anything private, such as addresses,
  names, domains and tokens.

## Change something

1. Fork the repository and make a branch from `main` (2.x) or `v3` (3.0).
2. Keep the change small and about one thing. Two small pull requests are reviewed faster than
   one large one.
3. Run the checks below.
4. Open a pull request that says what you changed, why, and how you tested it. Say plainly what
   you could not test.

Nothing is merged without a review by a maintainer and green checks.

### How merges are guarded

GitHub holds a pull request until these results are green:

| Result | For | What it means |
|---|---|---|
| **Menu checks** | `main` | Every test of IBRAMENU 2 passed |
| **Platform checks** | `v3` | Every test of IBRAMENU 3 passed, or the pull request changes nothing in `platform/` |
| **Owner approval** | `main` and `v3` | The maintainer approved this exact commit, or the change doesn't need it |

**Owner approval** waits for the maintainer when a pull request goes into `main`, or when it
changes one of these in `v3`, because they decide what is released, what runs as root on
people's servers and what the rules are:

- `.github/` (the checks themselves)
- `platform/release/`, `platform/packaging/`, `platform/Dockerfile`, `platform/.dockerignore`
  and `platform/compose.yaml`
- the agent: `platform/cmd/ibramenu-agent/`, `platform/internal/agent/` and
  `platform/cmd/ibramenu-release/`
- `platform/internal/hosts/install.sh`, the script that runs as root on every server you add
- `platform/catalogue/` (the app recipes and their checks) and `platform/go.mod` and
  `platform/go.sum`, because they are built into the agent
- the rule files: `CONTRIBUTING.md`, `SECURITY.md`, every `CLAUDE.md`, `CODEOWNERS` and
  `.claude/`

The check shows "Waiting for the owner" until the maintainer opens its **Details**, chooses
**Review deployments** and approves. The approval is for one commit, so a new push asks again.
You don't have to do anything. The check only reads the names of the changed files: it never
downloads or runs a pull request's code, and it always runs as it is in `main`, so a pull
request can't change its own check.

### IBRAMENU 2

To add an app, copy a simple one such as
[Dozzle](MenuOptions/Submenu%20Tools/Dozzle/Dozzle.sh) and change its settings. New apps are
better placed in the 3.0 catalogue now, though: 2.x mainly gets fixes.

Run the checks before you open a pull request. They need Docker Compose, but do not install
anything on your machine:

```bash
for test in tests/test-*.sh; do "$test" || break; done
```

A fix that changes what people need to do gets a line in [CHANGELOG.md](CHANGELOG.md), and a
security fix that needs a step from people who already installed an app gets a notice under
"Security" in the [README](README.md#security).

### IBRAMENU 3

Everything is in `platform/` on the `v3` branch. Its
[developer page](https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/develop.md) lists the
commands and the folders. In short, with Go, Node.js and `make`:

```bash
git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
make test     # checks and tests the server and the web interface
make run      # builds and starts it on https://127.0.0.1:8090
./bin/ibramenu demo    # after "make build": made-up servers to try a change on
```

- **Add an app** by writing a recipe: an `app.yaml` and a normal `compose.yaml`. No Go needed.
  The [catalogue guide](https://github.com/ibracorp/ibramenu/blob/v3/platform/catalogue/README.md)
  explains the format and its checks.
- **A change people will see** gets a line in
  [platform/CHANGELOG.md](https://github.com/ibracorp/ibramenu/blob/v3/platform/CHANGELOG.md)
  under "Not released yet", and the page of the guide in `platform/docs/` is updated in the same
  pull request.
- **Text on a page** is written in plain, everyday English: "Couldn't reach the server", not
  "Connection failure". Say what happened and what the person can do next.
- **Never test against servers you depend on.** The demo, the fake Proxmox server
  (`go run ./internal/proxmox/proxmoxtest/fakeproxmox`) and a throwaway virtual machine are there
  for that.

## Good to know

- Be kind. People here give their free time, on both sides of a pull request.
- Parts of IBRAMENU are written with the help of AI, reviewed and tested by people. The
  [README](README.md#in-memory-of-discduck) says more about why. If you use such tools yourself, you are still the one
  who answers for the change: read it, run it, and say how you tested it.
- Releases are published by the maintainers. The key that signs the agents of IBRAMENU 3 is
  kept offline and is never part of a pull request.
