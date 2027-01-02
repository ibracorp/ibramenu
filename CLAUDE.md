# Working on IBRAMENU with Claude

This page is read by Claude Code at the start of a session. It holds what is easy to get wrong.
People will find the same things in [CONTRIBUTING.md](CONTRIBUTING.md).

## Two versions, two branches

| | IBRAMENU 2 | IBRAMENU 3 |
|---|---|---|
| What it is | The Bash menu: top folder, `MenuOptions/`, `tests/` | The web platform in Go and React: `platform/` |
| Branch | `main` (stable, what people install) | `v3` (early preview) |
| Gets | Security and reliability fixes only | New features |
| Checks | `for test in tests/test-*.sh; do "$test" \|\| break; done` | `cd platform && make test` |

- A pull request for 3.0 goes to `v3`, never to `main`. `platform/` does not exist on `main`.
- `main` is merged into `v3` from time to time, never the other way round, so shared files
  (README.md, CHANGELOG.md, CONTRIBUTING.md, SECURITY.md, `.github/`) are changed on `main`.
- When working in `platform/`, read [platform/CLAUDE.md](platform/CLAUDE.md) first.

## Rules that always apply

- Never commit to `main` or `v3` directly. Work on a branch, in small pull requests, tested
  before pushing. Say plainly in the pull request what could not be tested.
- Nothing is merged, tagged, released or published without the maintainer's say.
- GitHub holds a merge until its checks pass: "Menu checks" for `main`, "Platform checks" for
  `v3`, and "Owner approval" for both. "Owner approval" waits for the maintainer's own click on
  everything for `main`, and in `v3` on the agent, the release and install files, the app
  recipes in `platform/catalogue/`, `platform/go.mod` and `go.sum`, `.github/` and the rule
  files such as this one
  ([CONTRIBUTING.md](CONTRIBUTING.md#how-merges-are-guarded)). Never approve it, and never look
  for a way around it: say that the pull request is waiting. No other workflow or program may
  report a result under one of those three names.
- "Owner approval" always runs as `.github/workflows/owner-approval.yml` is in `main`, also
  for `v3`. Its list of guarded files is changed there, with `tests/test-owner-approval.sh`.
- Never run anything against real servers. Use the tests, the demo, the fake Proxmox server
  and throwaway containers. Ask before anything destructive or privileged.
- The project owner is **Sycotix** in everything public: code, guides, commits, pull requests.
  Keep real names, hostnames, addresses, domains and tokens out of the repository.
- The licence is GPL-3.0-or-later, written that way everywhere. The LICENSE file is never edited.
  The names and logos are covered by [TRADEMARKS.md](TRADEMARKS.md): write ™, never ®.
- The Bash menu and its install paths keep working.
- Private keys never enter the repository, a pull request or a chat. The key that signs the
  agents of IBRAMENU 3 is kept offline by the maintainer: never make one for them or ask for it.
- Keep 3.0 light: one Go program, SQLite, no extra services (Redis, Postgres, Kubernetes)
  without a strong reason.

## Writing

Guides and every text a person sees are in plain, everyday English, in full sentences:
"Couldn't reach the server", not "Connection failure". Say what happened and what to do next.
The README covers both versions. At each new 3.0 preview, check its release link, the version
in its download command (it names a release, never the `v3` branch), the number of apps, the
roadmap table, the caution under "Try the preview" and the screenshots in `docs/images`.

## IBRAMENU 2

- The scripts run as root on people's servers. A fix must not restart or change apps that are
  already installed.
- A fix that changes what people do gets a line in [CHANGELOG.md](CHANGELOG.md). A security fix
  that needs a step from people who already installed an app gets a notice in `docs/` and a
  line under "Security" in the README.
- Tests named `-live` need Docker and run on GitHub. The others need Docker Compose only to
  read Compose files, and install nothing.
