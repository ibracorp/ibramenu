# When something goes wrong

Find the line that matches what you see. If nothing here helps, [tell us](#report-a-problem):
the last section says what to send, and what to keep to yourself.

## The page doesn't open

- **The browser warns "Your connection is not private".** That is expected the first time:
  IBRAMENU made its own certificate. Choose **Advanced** and continue. [HTTPS](https.md#https)
  shows how to check that the warning is about your IBRAMENU.
- **Nothing answers.** Check that IBRAMENU is running, and read the last lines of its log:

  ```bash
  docker compose ps && docker compose logs --tail 50 ibramenu      # with Docker, in its folder
  sudo systemctl status ibramenu && sudo journalctl -u ibramenu -n 50   # without Docker
  ```

  A setting it can't use is named in the last line, such as `IBRAMENU_LISTEN must look like
  127.0.0.1:8090`. [Settings](settings.md) lists them all.
- **It answers on the machine itself, but not from another computer.** It may be set to listen
  on that machine only, or a firewall is closing port 8090. See
  [Who can open it](https.md#who-can-open-it).
- **It stopped after an update.** [Go back to the version before](update.md#go-back-to-the-version-before),
  then tell us what the log said.

## You can't sign in

- **You need the setup code.** It is in the log, and a new one is made at every start until the
  first account exists: `docker compose logs ibramenu`, or `sudo journalctl -u ibramenu`.
- **You forgot your password, or lost your phone and the recovery codes.** An administrator can
  reset it under **People** on the Account page. If you are the only one, one command on the
  server does it: see [Your password and two-factor codes](people.md#your-password-and-two-factor-codes).
- **Right two-factor codes are refused.** Codes depend on the time. Check the clock of the
  machine that runs IBRAMENU, and of your phone.
- **"Too many attempts."** Wait for as long as the message says. Behind a reverse proxy everyone shares one
  address unless `IBRAMENU_TRUSTED_PROXIES` names the proxy: see
  [Behind a reverse proxy](https.md#behind-a-reverse-proxy).

## A Proxmox server shows a problem

- **"Couldn't reach ..."** The machine that runs IBRAMENU can't connect to that address on port
  8006. Try it from that machine: `curl -k https://<address>:8006/api2/json/version`. A firewall,
  a VPN that is down or a changed address are the usual reasons.
- **"This server's certificate isn't the one you confirmed."** Proxmox renews its own
  certificate from time to time, and you may have replaced it. An administrator presses
  "Confirm the new certificate" where the server is listed, compares the fingerprint with the
  one Proxmox shows, and confirms with their password:
  [When a server's certificate changes](proxmox.md#when-a-servers-certificate-changes). If the
  fingerprints differ, find out why before you continue. If you reinstalled the node, remove
  the connection and connect it again.
- **"Proxmox rejected the token."** The token was deleted or changed on the node. Remove the
  connection and connect it again with the command the page shows.
- **Buttons to start, stop or snapshot a guest are missing.** Actions are off for this server
  until you allow them, or your role is viewer. See
  [What the setup command does](proxmox.md#what-the-setup-command-does) and
  [People and roles](people.md#people-and-roles).
- **An action failed.** Open **Activity**: the line says what Proxmox answered. The task is also
  in the node's own task list, with its full log.

IBRAMENU supports Proxmox VE 9. Proxmox VE 8 has reached its end of life and is not tested: it
may work, but update the node before you report a problem with it.

## A Linux server shows "Offline"

On that server:

```bash
sudo systemctl status ibramenu-agent
sudo journalctl -u ibramenu-agent --since "10 minutes ago"
```

- **The service isn't running.** Start it with `sudo systemctl start ibramenu-agent`, and read
  the log if it stops again.
- **It runs, but can't connect.** The server has to reach IBRAMENU on port 8443. A firewall, or
  an address of IBRAMENU that changed since the server was added, are the usual reasons. If the
  address changed, tell the server the new one with
  [one command](linux-servers.md#if-ibramenus-address-changes). It keeps its entry and history.
  The agent's log now says which address it tried and why that failed.
- **A button asks you to update the agent, or the agent never updates.** See
  [Update the agent](linux-servers.md#update-the-agent).

## "Changes to ... are turned off for this server"

The server decides what IBRAMENU may do, and IBRAMENU can't change that from the web page. The
message shows the command to run on that server, as root.
[Change what a server allows](linux-servers.md#change-what-a-server-allows) explains the three
levels. If every limit of a server suddenly reads "off", look at its tile: a typing mistake in
its policy file is shown there with the reason.

## An app won't install or update

- **The check before installing says "Blocked".** It says why: a port that is taken, a folder
  that is missing, Docker that is not installed or not allowed. Fix that on the server and
  check again.
- **It installed, but the app doesn't start.** Open the server's **Docker** view and read the
  container's log. Most of the time a folder has the wrong owner or a value is missing.
- **An update broke it.** Use **Undo update** on the app: see [Apps](apps.md).

## An alert didn't arrive

Open **Alerts** and press **Send a test** on that place. It says why sending failed. The list of
recent alerts on the same page shows what was sent and what was not. See [Alerts](alerts.md).

## Something else

- [What it does not do yet](limits.md) lists what is missing or untested, so check whether it
  is a known gap.
- **Activity** in the menu shows every change IBRAMENU made and how it ended, and the audit log
  shows who asked for it.
- The log of IBRAMENU itself: `docker compose logs ibramenu`, or `sudo journalctl -u ibramenu`.
- A line in that log that says **"a background task crashed"** is a fault in IBRAMENU, not in your
  setup. IBRAMENU carries on: the web interface stays up and the task is started again after a
  pause, which grows to five minutes if it keeps crashing. A scheduled run, a patch run, an
  install of several apps, a new guest or an alert that crashes three times in a row is ended as
  failed, so that the others go on. Please [report it](#report-a-problem) with those log lines.

## Report a problem

Open **Help** in IBRAMENU (under **Settings**, or the link at the foot of every page) and choose
**Report a problem**. It opens a short form on GitHub. For a question, the
[Discord](https://discord.gg/VWAG7rZ) is quicker. For a security problem, please use
[private reporting](https://github.com/ibracorp/ibramenu/security/advisories/new) instead.

A good report says what you did, what you expected and what happened, and has the diagnostics
file attached.

### The diagnostics file

On the **Help** page, an administrator presses **Show the file**, reads it, and then presses
**Download** or **Copy**. What you save is exactly the text the page shows, and IBRAMENU sends
it nowhere: you attach it yourself.

It is safe to post in public. It is built from a fixed list of what may be in it, not by taking
secrets out of something larger:

| In the file | Not in the file |
|---|---|
| Versions of IBRAMENU, Proxmox VE, Proxmox Backup Server, the agents, each server's system and kernel | Names of people, servers, nodes, guests, apps, schedules or alert places |
| How many servers, nodes, guests, storages, people and schedules there are | Addresses, hostnames, domains and hardware addresses |
| Which settings are on or off, never their values | Tokens, passwords, keys, fingerprints and setup codes |
| What each Linux server allows (`off`, `read-only`, `manage`) | Messages, logs and anything a program printed |
| How many actions ended well or failed in the last seven days, by kind | What an action was about |

Servers are numbered ("server 1"), not named. A word IBRAMENU doesn't know, such as an unusual
kind of storage, is written as `other`, and text that doesn't look like a version number as
`unknown`.

### Logs

Sometimes we ask for log lines as well. Logs are different: they can hold names, addresses and
what a service printed. Read them before you post them, and take out anything private.
