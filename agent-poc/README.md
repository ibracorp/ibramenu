# Agent proof of concept

A small, throwaway version of the IBRAMENU 3.0 agent for Linux and Docker
hosts. It exists to answer one question before Linux management is built:
**is the plan's agent design secure and workable?**

Short answer: **yes, with six changes to the plan**, listed under
[Recommendation](#recommendation). Nothing here is used by `platform/`, and
none of it is meant to ship as it is.

## What was built

| Part | What it is |
| --- | --- |
| `cmd/ibramenu-agent` | The agent. One program that runs as two processes (see below). |
| `cmd/poc-server` | A stand-in for the server's agent port: codes, agents, a queue of requests. |
| `cmd/poc-sign` | Plays the project's release signing in tests. |
| `internal/ops` | Every operation, defined once and apart from how a request arrives. |
| `internal/hostexec` | Carries out operations on the host. The only code that needs root. |
| `internal/policy` | The file on the host that says what IBRAMENU may do there. |
| `internal/trust` | Keys and pinned TLS for both sides. |
| `internal/update` | Checks a new agent release against the project's release key. |
| `e2e/` | The attack tests. |

It uses only Go's standard library.

## The design that was tested

**Joining.** The server shows a command with a single-use code and the
fingerprint of the server's key. The agent makes its own key on the host,
connects, checks the server's fingerprint *before* it sends anything, and
hands over the code. The server stores the agent's public key. From then on
each side recognises the other by its key alone. There is no certificate
authority to run, and nothing expires on its own.

**Connection.** The agent always calls the server, so a managed host opens
no port. It waits on a long request and the server answers when there is
work.

**Two halves.** The half that talks to the network ("link") runs as the
user `ibramenu-agent`, with no root rights and no capabilities. The half
that does the work ("helper") runs as root and never touches the network.
The link passes each request to the helper over a local socket. The helper
trusts neither the server nor the link.

**Limits live on the host.** `/etc/ibramenu-agent/policy.json` belongs to
root on the host:

```json
{ "level": "maintenance", "services": ["nginx.service"], "docker": true, "self_update": true }
```

The helper reads it for every request. No operation writes it. Without the
file, the host is read-only.

**A fixed list of operations.** `system.info`, `updates.list`,
`updates.install`, `service.restart`, `docker.containers.list`,
`docker.container.restart`, `agent.update`, and `compose.deploy` (defined,
not built). Each has typed values with strict rules. Programs are started
with separate arguments, never through a shell.

**Docker.** The helper talks to `/var/run/docker.sock` itself and sends
only calls it builds from checked values. The socket is not put on the
network, not mounted into a container, and not readable by the link.
Container settings that hold passwords are left out of the answers.

**Updates of the agent.** A release is accepted only if the project's
release key signed it, it is newer than the running version, and the new
program passes a start-up check without root. The server only passes the
files along.

## How to run the tests

```sh
go test ./...                 # 16 unit tests, a few seconds
e2e/test-containers.sh        # 55 checks, about a minute; needs Docker, Go and jq
AGENTPOC_DISPOSABLE_VM=yes e2e/test-vm.sh   # real systemd and apt; throwaway machines only
```

`test-containers.sh` starts a server, a Debian 12 host, an Ubuntu 24.04
host and a container to manage, all disposable, and removes them at the
end. `test-vm.sh` installs a user and a service as root, so it runs on
GitHub's runners and refuses to start elsewhere unless told to.

## What held up

Measured against the plan's four pass conditions, plus Docker:

| The plan asked | Result |
| --- | --- |
| Enrols with a single-use code; a revoked agent is refused | **Held.** A code works once, expires, and is stored only as a hash. A server with the wrong key gets nothing, and the code stays usable. A revoked agent gets no more work, and its key cannot enrol again. |
| Lists updates, restarts one approved service, rejects anything outside its fixed list | **Held.** Unknown operations, extra fields, shell text in a service name, options in place of package names, and Docker API paths in place of container IDs were all refused, and nothing ran. |
| The server cannot raise the limit set on the host | **Held.** Also when the attacker is *inside* the agent's network half: it gets the same refusals from the root helper, and cannot read the Docker socket, change the policy or replace the program. |
| Recovers from a lost connection, a server restart and a failed update of itself | **Held, with one gap** (below). A killed link is restarted, queued work runs after a network cut, agents survive a server restart, and a signed release that cannot start is not installed. |
| Reaches Docker without exposing the socket | **Held.** Lists and restarts containers through the helper only. Running commands in a container is not on the list. |

Cost on a host: one 7.6 MB program and about 20 MB of memory for both
halves together.

## What did not hold, or was not proven

1. **An update that starts but cannot connect is not undone.** The old
   program is kept as `.prev`, but nothing switches back on its own. The
   real agent needs a watchdog: if the new version has not reached the
   server within a minute, go back.
2. **One level is too coarse.** The plan has read-only, maintenance and
   full control. To pass the plan's own test ("restart one approved
   service") the policy already needed three more switches: a list of
   services, Docker on or off, and self-update on or off. A host where
   IBRAMENU may patch the system but only look at Docker is a normal wish.
3. **Read-only is not harmless.** Docker's own container list includes
   labels, and its detail view includes every environment variable. The
   proof of concept strips these. Logs are the same risk and were not
   built. "Read-only" must mean "a chosen set of facts", not "everything
   readable".
4. **The server needs a second port with its own encryption.** The web
   interface has no HTTPS of its own today, and a reverse proxy in front
   of it would end the agent's encrypted connection early, which breaks
   the key check in both directions. The agent port has to be reached
   directly.
5. **Losing the server's key cuts off every agent.** That is the price of
   pinning. The key must be part of IBRAMENU's backup, and re-enrolling
   must be easy.
6. **A request whose answer is lost stays "sent".** The server does not
   send it again, because restarting or patching twice by accident is
   worse. The interface has to show such a request and let a person decide.
7. **Not tested here:** a real Proxmox VM or LXC (containers and GitHub's
   Ubuntu runner stood in), ARM hosts (it builds, it was not run), Debian
   with real systemd, the temporary SSH key that installs the agent on a
   new server, Compose deployment, and many agents at once.

A taken-over server can still do everything a host's policy allows:
restart the listed services, install offered updates, restart containers.
That is by design, and it is why the default level is read-only.

## Recommendation

Build Linux management on this design, with these changes to the plan:

1. **Keep the two halves.** The plan describes one agent. Splitting it
   costs little and means a fault in the network code does not give root.
2. **Pinned keys instead of a certificate authority**, on a separate agent
   port (for example 8443) that IBRAMENU encrypts itself.
3. **Limits per area instead of one level**: system, services, Docker,
   each with its own setting in the host's file, shown in the interface.
4. **The level is typed on the host and visible.** The install command
   that the interface shows carries it as plain text (`--level read-only`),
   it defaults to read-only, and only root on the host can change it later.
5. **Agent releases are signed with a project key that never sits on an
   IBRAMENU server**, with a refusal to go backwards and a watchdog that
   undoes an update that cannot connect.
6. **Install the agent as a program on the host, not as a container.** As
   a container it would need the Docker socket mounted, which is the thing
   this design avoids.

**Agentless SSH and Ansible stay open.** Every operation is defined apart
from its carrier, and `ibramenu-agent op` runs one request on the host with
the same checks, which is what an SSH carrier would call. One honest limit:
SSH with *nothing* installed on the host cannot have limits enforced by the
host. It would be a weaker mode, and should be labelled as one.
