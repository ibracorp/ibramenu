# How it works

For people who want to know what IBRAMENU does under the bonnet before they trust it with their servers.

## How sign-in works

- Passwords are saved as Argon2id hashes, and sessions as SHA-256 hashes. A session lasts seven days.
- With `IBRAMENU_SIGN_OUT_AFTER_MINUTES`, a session also ends when its person has done nothing
  for that long, for example on a computer they walked away from. Clicks, keys, touches and
  changes count. What an open page asks the server by itself every few seconds doesn't. It is off
  unless you set it, because a page that you leave open on purpose, such as Home on a wall
  screen, would sign out too. The server decides, so the session is gone for good, in every tab.
- A wrong password at sign-in is listed under **Activity**, in the audit log, with the address it
  came from. The name is only kept if it is an account's: people type their password into the
  wrong box. Past 30 in ten minutes, one line says that more follow and the rest is in the
  server's log, so that a stranger can't fill the audit log.
- After five wrong attempts, an address waits a minute, and then longer each time, up to 15 minutes.
- Wrong passwords are also counted for each account, from all addresses together, because someone
  with many addresses gets five tries from each. After 20 wrong passwords for one account within
  an hour, tries from addresses that never signed in to that account are held back to one a
  minute, all of them together, until an hour has passed without a wrong password. An address
  that you signed in from before is not held back, so your own guesser can't lock you out at home.
  From a new place you may have to wait for a turn while it lasts, and
  `ibramenu reset-password` always works. The audit log says when it starts, and the alert
  "Someone may be guessing a password" tells you. IBRAMENU remembers the 20 newest networks that
  each account signed in from.
- A new password is only accepted together with the current one, with the same limit on wrong
  attempts. It ends every other session, so a device that was signed in with the old password is
  not any more.
- Two-factor codes follow RFC 6238 (SHA-1, six digits, 30 seconds), which every authenticator app
  supports. The code before and after the current one is accepted too, and each code works once.
  The shared secret is encrypted with the key file, and recovery codes are saved as SHA-256 hashes,
  so a copy of the database alone gives neither.
- Wrong codes are counted for the account, not the address, with the same waits as wrong passwords.
  They are only checked after the right password, so a stranger cannot make you wait.
- Turning two-factor codes on ends every other session, because those only needed the password.
- `ibramenu reset-password` also turns two-factor codes off. It is the last way in, and it only
  works for someone who can already read the database and the key file.
- Changes that another website asks for in your browser are refused.
- The API is closed by default. New routes go in `private` in `internal/server/server.go`, with
  `s.route`, which takes the least [role](people.md#people-and-roles) that may use the route. The role is
  read from the database for every request, so a changed role or a removed account counts at once.
  `TestWhoMayChangeWhat` lists what a viewer and an operator may change, and fails for a new route
  that is not on it; `TestRolesOnEveryRoute` asks for every route as each role.
- Changes to the accounts (add, role, reset, remove) need the administrator's own password again.
  The last administrator cannot be demoted or removed.

## How Proxmox connections work

- IBRAMENU reads Proxmox through its API with an API token. That token is only used to read, so it
  needs no more than the `PVEAuditor` role.
- Actions use a second token, which is asked for separately and only needs the rights `VM.PowerMgmt`,
  `VM.Snapshot`, `VM.Snapshot.Rollback`, `VM.Backup` and `Datastore.AllocateSpace`.
  One with more rights is only accepted after a warning that lists them. It is used for the action
  itself and to ask Proxmox how the task ended, and for nothing else.
- Before an action, IBRAMENU asks Proxmox where the guest is and what state it is in. It refuses
  templates, guests on a node that is off, and a second action while one is running for the same guest.
- Rolling back to a snapshot and deleting one check your password again on the server, with the same
  limit on wrong attempts as signing in, and compare the name you typed with the name Proxmox reports.
  Neither the password nor what you typed is saved.
- A backup is asked for with `remove=0`, so Proxmox deletes nothing, and with zstd compression. The
  storage is checked first: it must allow backups and be available on the node of the guest.
- A restore is asked for with a new ID that IBRAMENU has checked is free, and never with `force`,
  so Proxmox itself refuses to replace a guest. `unique=1` gives the copy new MAC addresses. The
  backup must be one that Proxmox lists for that guest, the storage must hold disks on its node,
  and the create token is the only one used. The new guest is not started.
- Every action is saved in the `jobs` table before Proxmox is asked, together with the name Proxmox
  gives its task. After a restart, IBRAMENU asks Proxmox about every job that was still running. A job
  that was cut off before Proxmox answered is shown as "Unknown", with a hint to check in Proxmox.
- A token that can do more than read is only accepted after a warning that lists what it can do.
- Proxmox makes its own certificate. You confirm its fingerprint once, and from then on IBRAMENU only
  talks to a server with exactly that certificate. The token is never sent before that check.
- The secret of a token is encrypted with the key file, and never shown again.
- The overview comes from three read-only requests to Proxmox for each server (`/cluster/resources`,
  `/cluster/backup` and `/cluster/backup-info/not-backed-up`), repeated every 30 seconds while the
  page is visible. Nothing from it is saved.
- "Needs attention" lists nodes that are offline, storage that is not available or at least 90% full,
  and guests that no backup job covers. Templates are not counted. Proxmox's own list counts a
  backup job that is turned off, so IBRAMENU also looks at the jobs themselves: a guest that is
  only in turned-off jobs is shown as "Backup job is off" and counts as not backed up. A job is
  read the way Proxmox reads it: by pool if it names one, otherwise by its list of guests,
  otherwise all guests except the excluded ones, and only on its node if it names one.
- The home page and the scheduled check also ask each node that is online for its pending updates
  (`/nodes/NODE/apt/update`), with the read-only token. That request only reads the node's own
  list. See [Pending updates of Proxmox itself](proxmox.md#pending-updates-of-proxmox-itself).
- The `audit_log` table records who signed in, who connected or removed a server, who turned actions
  on or off, and every action on a guest: when it was asked for or refused, and how it ended.

## Release key

Agents only update themselves to programs signed with the project's release key. Its private half
is kept offline by whoever publishes IBRAMENU. It is never on GitHub and never on an IBRAMENU
server. Its public half is in `release/public-key` and is built into every agent.

A release is signed on the publisher's own computer. The build on GitHub then makes the same
agents again, byte for byte, and only puts them in the image when they fit those signatures. So
the image holds signed agents, and GitHub never sees the key. How that works, and the steps for
making the key and signing a release, are in [release/README.md](../release/README.md).

To try agent updates with a key of your own:

```sh
go run ./cmd/ibramenu-release keygen ~/my-test.key   # prints the public half
make build VERSION=3.0.1 RELEASE_PUBLIC=<the public half> RELEASE_KEY=~/my-test.key
```

Each program in `bin/agents` gets a `.sig` file beside it, which IBRAMENU hands out with the
program. Several public halves, separated by commas, are accepted, so a key can be replaced over
two releases.

The container image gets a statement of its own, signed by GitHub, that says which run of the
release workflow built it and from which commit. It starts with the preview after
`3.0.0-preview.1`, and has not run for a real release yet. With the GitHub command line you can
check an image before you run it:

```sh
gh attestation verify oci://ghcr.io/ibracorp/ibramenu:3.0.0-preview.2 --owner ibracorp
```

The packages for installing without Docker get the same kind of statement:

```sh
gh attestation verify ibramenu-3.0.0-preview.2-linux-amd64.tar.gz --owner ibracorp
```

The build steps on GitHub and the images the build starts from are named by their exact
contents, not by a tag that can be moved. To move to a newer one, change the version in the
comment and the long number together.

## How the agent for Linux servers works

- The agent is one program, `ibramenu-agent`, that runs as two processes. The half that talks to the
  network runs as the user `ibramenu-agent`, with no rights. The half that does the work runs as root
  and never touches the network. It checks every request, also those from its own other half.
- What a server allows is in `/etc/ibramenu-agent/policy.json` on that server, with one level for its
  system, its services and Docker: `off`, `read-only` or `manage`. The root half reads it for every
  request. Nothing that IBRAMENU sends can change it. Without the file, everything is read-only. Root
  changes it with `ibramenu-agent allow`, which checks before it writes. A file that can't be
  read allows nothing, and the agent tells IBRAMENU why.
- With every call the agent names the changes it is working on, and a mark that it makes up each
  time it starts. From the first, IBRAMENU ends a change that got lost. From the second, it
  tells when two machines call with one key: a mark that comes back after another one called
  can only mean two running agents.
- The package manager is started as a systemd service of its own (`systemd-run`), so it outlives
  a restart of the agent.
- The agent only carries out operations from a fixed list in `internal/agent/ops`. So far that is
  `agent.info` (its version and what the server allows), `system.info` (a chosen set of facts
  about the system), `services.list` and `service.logs` (the latest lines of one service, at most
  1000 lines and 200 KB), `updates.list`, and three that need `manage`: `updates.refresh`,
  `updates.install` and `service.restart`. It never runs a command that IBRAMENU sends, and never
  uses a shell.
- `updates.install` takes package names and versions, and checks them against what the server's own
  package manager offers at that moment. Only an upgrade of an installed package to exactly the
  offered version passes. So it cannot be used to install another package, to downgrade one, or to
  pass an option to `apt-get`.
- Apps are seven more operations: `apps.list`, `apps.plan` and `apps.progress` need Docker
  `read-only`, `apps.apply`, `apps.remove`, `apps.undo` and `apps.point.remove` need `manage`. An
  undo names an app and one of its restore points, and nothing else: the Compose file it starts
  the app from is the one the agent wrote itself before the update, kept where only root can reach
  it, and the data is unpacked through `os.Root` into the app's own folder. The catalogue is built
  into the agent.
  A request names an app, the fingerprint of the recipe that the person was shown, and values for
  the settings that the recipe declares. It cannot carry a Compose file, an image, a command, a
  secret or the place of a storage folder, and the agent refuses it when its own recipe has
  another fingerprint. The one value that changes how an app is published is `BIND_ADDRESS`: it
  must be empty or an address that the server itself has. Docker Compose is only given files from `/var/lib/ibramenu-apps`, which
  the agent wrote itself. Everything written inside an app's folder goes through `os.Root`, so a
  link that an app planted there leads nowhere. Special access and the folders a person may
  point an app at are limited by `app_access` and `app_folders` in the policy file.
- Changes are saved in the table `linux_jobs` before the agent is asked, and are handed to the agent
  once. The agent keeps calling IBRAMENU while a change runs, and delivers the outcome when it can.
- The agent does not restart its own service.
- `agent.update` is the one operation where the network half does more than pass a request on: it
  fetches the program and its signature into its own folder. The root half reads those two files
  without following links, checks the signature on what it read, and only then saves the program in
  root's folder. The check is in `internal/agent/release`: Ed25519 over a manifest with version,
  kind of processor, size and SHA-256.
- The watchdog is the old agent itself. It stops both of its halves, runs the new program as a
  child, and waits for the new network half to say that IBRAMENU answered it. Then it moves the new
  program into place and continues as that program, in the same process, so systemd sees no stop.
  After a power cut in the middle the old program starts, because it was never moved.
- A patch run is saved in `linux_patch_runs` and `linux_patch_steps`. Every two seconds IBRAMENU
  looks at the saved state and takes the next step, so nothing about a run is kept only in memory.
- A server is added with a single-use code. IBRAMENU keeps only the hash of the code. The agent
  makes its own key on the server, checks the key of IBRAMENU before it sends the code, and from then
  on each side recognises the other by its key alone. There is no certificate authority.
- After ten wrong codes, everyone waits a minute. Removing a server makes IBRAMENU forget its key.
- What an agent says about its server is saved in a fixed form, and only the facts IBRAMENU knows.
- Services and logs are asked for when you open them, and are not saved. The name of a service is
  checked by IBRAMENU and again by the agent, and is passed to `journalctl` as one argument.
- The same operations can be run on the server itself: `echo '{"op":"system.info"}' | sudo
  ibramenu-agent op`, with the same checks. A later SSH or Ansible carrier would use this.
- A break-in to IBRAMENU can still do whatever a server's policy allows. That is why the default is
  read-only.
