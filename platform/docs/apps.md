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
- Open each new app straight away and set up its first account. Several apps let the first
  visitor become the administrator.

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
