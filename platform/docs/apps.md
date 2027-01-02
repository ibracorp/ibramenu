# Apps

**Apps** in the menu installs apps from the catalogue on a Linux server that runs Docker and whose
policy file has `"docker": "manage"`. Choose the server, choose an app, fill in its settings and
press **Check**. The server then answers what would happen: the folders and ports the app gets,
the images it downloads, the special access it asks for, and anything that stands in the way,
such as a port that is in use. Nothing changes until you press **Install**. Then the page shows
each step as it runs and says plainly which step succeeded and which failed.

- **Where things are.** An app's data is in `/opt/appdata/<app>/`, where IBRAMENU 2 kept it, with
  a copy of its `compose.yaml` and `.env` beside it for you to read. The files that Docker Compose
  is really given are in `/var/lib/ibramenu-apps/<app>/`, which only root can open, so an app that
  can write to its own folder cannot change how it is started.
- **Passwords and keys** that a recipe calls secrets are made on the server and stay there.
  IBRAMENU never sees them. A password that you type yourself is sent to the server once; the
  saved copy of that request is encrypted and wiped when the server has fetched it.
- **Special access.** Some apps ask for more than a folder and a port: the Docker socket, the
  host's network, a device. A server refuses those until its policy file allows them, for example
  `"app_access": ["docker-socket", "host-network"]`. A value can be narrowed, such as
  `"device:/dev/dri"`. Folders that you choose yourself, such as a media library, must be under
  `/mnt`, `/media` or `/srv`, or under what `"app_folders": ["/data"]` names instead. Both can be
  given when the agent is installed, with `--app-access` and `--app-folders`.
- **When an install fails**, everything stays where it is, so you can read the step that failed,
  change a setting and install again, or remove the app.
- **Change** writes new settings and starts the app again. The previous files are kept first. If
  the app does not answer afterwards, they are put back and the app is started as it was.
- **Update** moves the app to a newer version. A newer version can change the app's data in a way
  the older one cannot read, so going back to the old image alone is often not enough. Before the
  update, IBRAMENU therefore saves a **restore point**: the Compose file and settings the app runs
  with, and a copy of its data. The new images are downloaded first, then the app is stopped for
  the copy, so it is down no longer than the copy takes. If the new version does not answer
  afterwards, the old version, settings and data are put back and the app is started as it was.
- **Update apps on a schedule** with a workflow on the Maintenance page:
  [App updates on a schedule](maintenance.md#app-updates-on-a-schedule). An app whose update
  needs a newer agent says "update available once the agent is updated": update the agent on the
  Linux servers page first.
- **Undo update** appears on an app that has a restore point. It stops the app, saves what the app
  has now as a restore point of its own, puts the earlier data, version and settings back and
  starts the app. Everything the app saved after the update is replaced, which is why it asks for
  your password, and why an undo can itself be undone. Good to know:
  - The copy covers the app's own storage folders under `/opt/appdata/<app>/` that its recipe
    marks as worth backing up. Folders that you chose yourself, such as a media library, caches,
    and Docker volumes are not copied.
  - Restore points are in `/var/lib/ibramenu-apps/<app>/points/`, which only root can open. The
    check before an update says how large the copy is and how much space is free there, and stops
    if there is not enough room. Untick **Copy the app's data before the update** to update
    anyway: the app is then not stopped for a copy, and an undo only brings back the version and
    settings.
  - The two newest restore points of each app are kept. **Delete this restore point** frees the
    space of one. Removing an app together with its data deletes its restore points too.
  - A restore point is not a backup: it is on the same disk as the app. Keep backing up the server.
- **Remove** stops the app and removes its containers. Its data stays unless you tick **Also
  delete its data** and type your password. Then the app's own folder under `/opt/appdata` and
  its Docker volumes are deleted. A folder that you chose yourself is never deleted.
- **Take over** appears for an app that IBRAMENU 2 installed. The server reads the old `.env` and
  `compose.yaml` as text, never runs them, and shows which values it keeps and which version the
  app moves to. Then it saves the old files, writes the new ones, downloads the images, removes
  the old containers and starts the app on the same data. Nothing is moved, copied or
  overwritten. If the app does not answer, the old files are put back and the old containers are
  started again. Folders outside the app's own folder that the old install used, such as a media
  library, are not carried over by themselves: compare the folders in the check with what the app
  used before. Read the app's note about its version first, and make a backup if it says so.

## Who can reach an app

Docker opens an app's port on **every address the server has**. On a home network that means
everyone on the network. On a rented server with an address on the internet it means everyone,
and many apps start without a sign-in, or hand the administrator account to the first visitor.

So the install form says two things, and lets you choose a third:

- **After installing**, above the settings: what the app is like at its first start, such as a
  starting password to change, "the first person to open it becomes its administrator", or the
  command that reads a password that was generated on the server. When several apps are
  installed in one go, each app's line appears under it as soon as it is installed. Afterwards
  the same words stay on the app's tile under **First steps**, open on the day of the install.
- **Where it can be opened from**, in the settings: every address of the server, which is the
  usual, one of its addresses, or only the server itself. See
  [Keep an app to one address](#keep-an-app-to-one-address).
- **Who can reach this**, with the result of the check: what the server's address says. The
  form for several apps shows it above its Install button, and the review of a new server with
  apps shows it too. A new server that gets its address from your network has none yet, so the
  review says that IBRAMENU can't tell, and names the apps that let a stranger in.

| The server's address | What the form says |
|---|---|
| An address on the internet | A red warning for every app that opens a port: anyone can reach it as soon as it starts, unless a firewall in front of the server blocks its port. |
| `100.64.0.0` to `100.127.255.255`, which Tailscale and some internet providers use | A red warning for an app that lets a stranger in: everyone on that network can reach it. |
| A private address, such as `192.168.1.20` | A plain note for an app that lets a stranger in: it is open to everyone on your network, and to the internet if your router forwards its port. |
| Anything else | That IBRAMENU can't tell. |

What IBRAMENU can and can't know:

- It knows **one** address of the server: the IPv4 address the server uses to reach other
  machines. It does not see the server's other addresses, and **no IPv6 address**. A server with
  a private IPv4 address and a public IPv6 address gets the plain note, although its apps can be
  reached from the internet.
- It can't see what is in front of the server: a router that forwards a port to it, or a
  firewall of your hosting provider that blocks one. So the form never says that an app can't be
  reached. No warning means IBRAMENU has nothing to go by, not that nobody can get in.
- **A firewall on the server itself, such as `ufw`, does not stop ports that Docker opens.**
  Docker adds its own rules in front of it. Use the firewall of your hosting provider or router,
  or put the apps behind a reverse proxy or a VPN.
- The address typed under **Address people use to reach this server** only changes the links
  IBRAMENU and some apps build. It doesn't change where the app's port is opened.
  **Where it can be opened from** does.

Which apps let a stranger in comes from each app's recipe, which follows the app's own guide.
It says what an app does when it is new, not what it does after you set it up.

### Keep an app to one address

**Where it can be opened from** is on the form of every app that opens a port of its own, when
you install it and later under **Change**. Administrators can set it.

| Choice | What it does | Good for |
|---|---|---|
| Every address of the server | The usual. The app answers on all of them, IPv6 included. | A server on a home network. |
| Only one address | The app answers on that address and on no other. The list shows the addresses the server has now. | A rented server with Tailscale or another VPN: choose the VPN's address, and the app is gone from the public one. |
| Only the server itself | No other device can open the app, and its tile has no **Open** link. | An app behind a reverse proxy or a tunnel that runs on the same server. |

Good to know:

- The check refuses an address the server doesn't have, because the app couldn't start on it.
  If the server's address changes later, as it can with an address from your router, an app
  that is kept to the old one won't start again until you choose another under **Change**.
- The **Open** link goes to the address you chose.
- It applies to all ports of the app. qBittorrent's port for incoming connections, for example,
  follows it too.
- An app that uses the server's network directly, such as Plex or Home Assistant, opens its own
  ports and has no such choice.
- Several apps installed in one go, a bundle, and the apps of a new server start on every
  address. Change them one by one afterwards.
- An app that IBRAMENU 2 installed and IBRAMENU took over stays on every address until you
  change it.

## When an app has an update

An app has an update when the recipe in your IBRAMENU **runs something else** than the one the
app was installed from: a newer image, another setting, another folder. A recipe whose words
were corrected, such as a label or a note, is not an update, and nothing is stopped for it.

When an update changes settings and keeps every image as it is, IBRAMENU saves a restore point
of the current settings and does not stop the app to copy its data, because the same version
of an app doesn't change its data into something it can't read.

Apps that were installed before IBRAMENU 3.0.0-preview.3 show **update available** once after
it, because every recipe gained the setting for the address it listens on. Where the app's
version stays the same, that update copies no data, and the app stays on every address.

A few apps are **updated by hand**: Authentik and Nextcloud, which must be upgraded one version
at a time, and Immich, whose release notes are to be read before a major version. Their note is
shown before the update, and scheduled app updates leave them to you.

## Install several apps at once

**Install several apps**, beside the Catalogue heading, installs a whole set on the chosen
server. Pick a **bundle**, such as "Media server", tick single apps, or both, then press
**Install**. It is for administrators.

- The apps are installed one after the other, each with its **default settings**: its usual port,
  `/mnt/media` as the media folder, and so on. To change a setting afterwards, press **Change**
  on the app.
- Before each app, the server runs the same check as for a single install. **If one app fails or
  is stopped by the check, the others still go ahead.** At the end the page lists every app as
  installed or not installed, with the reason, such as a port that is in use. **Choose the
  missing apps again** opens the form with those apps ticked, once you have dealt with the reason.
- Some apps can't be ticked: one that needs a setting only you know, such as an API key ("needs
  settings"), one that needs special access the server doesn't allow yet ("needs access"), and
  one that is on the server already. Install those on their own, from their tile.
- **Stop after this app** lets the app that is being installed finish and leaves the rest alone.
- The form adds up the memory the chosen apps recommend and shows it beside the server's memory.
- Before you press **Install**, the form says [who can reach the apps](#who-can-reach-an-app),
  going by the server's address, and names the ones that have no sign-in or let the first
  visitor become the administrator. In a set this matters more, because the apps start one
  after the other while you aren't looking.
- Open each new app straight away and set up its first account. Each installed app says under
  its name what to do first.

A bundle is only a list of apps that go well together. Each app is still installed from its own
recipe, exactly as if you had chosen it yourself. The same choice is offered when you
[create a server](create.md#install-apps-on-the-new-server).

Not yet tried on a real server: so far it has run in the tests and in the demo.

The server only installs what is in the catalogue that its own agent was built with. If IBRAMENU
has a newer catalogue than a server, the page says so, and that server needs a newer agent first.

## An app is missing

Press **Request an app** beside the catalogue's heading, or search for the app: when nothing
matches, the page offers the same link with the app's name filled in. It opens a short form on
GitHub, so you need a GitHub account. Look through
[what others asked for](https://github.com/ibracorp/ibramenu/issues?q=is%3Aissue%20is%3Aopen%20label%3A%22app%20request%22%20sort%3Areactions-%2B1-desc)
first and give a thumbs-up to an app you want too: the most wanted apps are added first. An app is
two small files, so you can also write it yourself:
[the catalogue guide](../catalogue/README.md) explains how.
