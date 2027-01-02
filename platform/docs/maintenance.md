# Maintenance: scheduled checks, patch windows and workflows

## Scheduled checks

The **Maintenance** page runs checks at the times you choose, and lists what needs attention. It
also runs [patch windows](#patch-windows), which install updates, and [workflows](#workflows), which chain a snapshot, updates, app updates and a check. A check only looks. It asks your servers nothing that they would not answer at their read-only level,
and it cannot change one.

To add one, give it a name and choose:

- **What to check**
  - Health: the agent is connected, the disk is under 90% full, no service has failed, no restart
    is waiting.
  - Updates: how many package updates are waiting, and how many of them are security updates. It
    does not fetch the package lists, so it says when a server's lists are more than a week old.
  - Docker: containers that are unhealthy or keep restarting, and images with a newer version. This
    asks the registries and downloads nothing.
  - Proxmox: nodes that are offline, storage that is unavailable or 90% full, guests that no
    backup job covers, and how many
    [updates of Proxmox itself](proxmox.md#pending-updates-of-proxmox-itself) are pending on each
    node.
- **Which Linux servers**: every one, also the ones you add later, or only the ones you tick.
- **Days, time of day and time zone.** The time is meant in the zone you choose from the list,
  which starts with the zone of your own device, whatever the clock of the computer that runs
  IBRAMENU shows. The page shows the next run in your own time.

**Run now** runs a check at once, whether it is on or off. **Turn off** keeps the schedule and
stops it from running by itself.

Each run is listed under **Latest results** with its report. A report starts with four numbers:
how many servers were checked, how many need attention, how many have something to note and how
many are fine. Below them you choose a view:

- **Needs attention** lists only the servers with a problem, and only their problems.
- **By server** lists every server on one line, the ones with the most to look at first. Press a
  server to see everything that was found on it.
- **By check** groups the findings by health, updates, Docker and Proxmox.

The box beside the views finds a server or a word in the report. **Export** saves the
report as a file on your own computer: a spreadsheet (CSV), text (Markdown) or a PDF.

A server that keeps an area to itself in its policy file is not asked about that area, and the
report says so. The latest 500 results are kept.

What happens in the awkward cases:

- IBRAMENU was not running at the planned time: the check runs once when it is back, however many
  times were missed, and its result says that it ran late.
- The run before is still under way: the new one is listed as "Skipped".
- IBRAMENU restarts during a check: the check starts again from the beginning.
- The clocks go forward and the time of day does not exist that night: it runs that much later. The
  clocks go back and it comes twice: it runs once.
- A check that is not done after 15 minutes is given up, with what it had found.

### When a server is removed

Removing a Linux server from IBRAMENU takes it out of every check, patch window and workflow that
named it, and the audit log says so. Schedules for "every server" need no change.

- A schedule that is left with **no server at all is turned off**, because it could only run and do
  nothing. Its card says so. Press **Change**, choose its servers and turn it on again.
- A server that you add later is never put into such a schedule by itself, also when it is the
  same machine added again: its number in IBRAMENU is new, and numbers are never used twice.
- If a run still finds that a chosen server is gone, for example after an older backup of
  IBRAMENU was restored, its result is "Needs attention" and says how many servers are missing.

### When IBRAMENU itself was off

A restart or an update takes seconds, and a run that was under way simply carries on. If
IBRAMENU was **off for more than an hour**, it doesn't: the time you chose for changes to your
servers is over, so a workflow, a patch window or a patch run that was running is ended where it
stood, and so is an install of several apps or a guest that was being created. Nothing is asked
of any server for it.

- A scheduled run ends as "Failed" with the reason, and keeps the report it had so far. In a
  patch run, the server that was being updated is marked as unknown, because IBRAMENU didn't see
  how it went, and the servers after it are skipped.
- Home says for three days what was ended, and the audit log has a line for each.
- Check the servers it names, then use **Run now** or wait for the next planned time.

The same happens after [a backup of IBRAMENU is restored](backup.md#back-up-and-restore-from-the-web-page),
however short the time was.

### When a run hangs

While a run is going, its schedule's next runs are skipped, so one that never ends would stop
its schedule without a word. IBRAMENU doesn't end such a run, because stopping half-way through
a server's updates can do more harm than waiting. It tells you instead, once:

- A **workflow** that is still running 6 hours after it began, a **patch window** 2 hours after
  its window closed, and a **check** after an hour.
- The run is marked in red on the Maintenance page and on Home, the audit log gets a line, and
  an alert goes to the places that hear about that kind of run. It says which step the run is at.
- Usually a task in Proxmox or an update on a server is stuck. End it there, and the run carries on.

You read the report on the page, or save it as a file. To be told when a check finds a problem,
add a place on the [Alerts](alerts.md#alerts) page.

## Patch windows

A patch window installs waiting updates by itself, at a time you choose. Nothing is installed
until you have turned a window on:

- A new window is saved **turned off**, and so is one that you change.
- **Turn on** asks for your password again, so an open browser is not enough.
- It only touches servers whose own policy file says `"system": "manage"`. Only root on a server
  can change that. With "every Linux server", the others are left out and the result says so.

Choose the servers, or every server that allows changes. Servers you tick are patched in the order
you ticked them, so put the one that matters least first. Choose whether it installs **security
updates only** (the default) or everything that waits, the days, the time, the time zone, and how
long the **window** is.

When the window opens, IBRAMENU asks each server to fetch its package lists and reads which
updates wait. Then it starts one [patch run](linux-servers.md#patch-several-servers-in-a-row) for the servers that
have some, with exactly those versions. So everything a patch run does applies: one server at a
time, a check before the updates, a health check after them, and a stop at the first server that
fails, with the servers after it not touched.

- **When the window ends**, no further server is begun. The server that is being patched finishes,
  because stopping a package manager halfway does more harm.
- **IBRAMENU was not running** when the window opened: if it is back inside the window, it starts
  with the time that is left. If the whole window passed, the result is "Missed" and nothing is
  installed until the next window. Updates are never installed outside a window.
- **IBRAMENU restarts** during the window: before the updates have started it asks the servers
  again, and after that it follows the same patch run. It never starts a second one for the same
  window.
- **Another patch run is under way**, yours or another window's: the window waits for it. If it has
  not ended when the window does, the result is "Missed".
- **You turn the window off or remove it** while it runs: it stops after the server that is being
  patched.
- A server that is not connected, is busy with another change, or whose package manager is in use
  is left out, and the result names it under "Needs attention".

A patch window **never restarts a server**, and takes no snapshot in Proxmox first: for that, use
a [workflow](#workflows). Its result lists the servers that need a restart to finish their updates.
A window cannot be run by hand: to patch now, use the patch run on the Linux servers page.

## Workflows

A workflow chains steps on each of its Linux servers and ends with one report. Add one on the
**Maintenance** page with **Add a workflow**, and choose at least two of these steps, or only
**Update apps**. They always run in this order:

1. **Snapshot or backup**: a snapshot in Proxmox of each server that is a guest there, taken before
   anything is changed, or a backup where you choose one (see below). It is a snapshot like the ones on the Proxmox page: without the memory of a running
   virtual machine. Its name starts with `ibramenu-wf`.
2. **Install updates**: the pending updates of the servers, security updates only or all of them,
   as one [patch run](linux-servers.md#patch-several-servers-in-a-row): one server at a time, each checked
   afterwards, and a stop at the first server that fails.
3. **Update apps**: every app from the catalogue that has an update ready, one at a time, each
   with a restore point first. See [App updates on a schedule](#app-updates-on-a-schedule).
4. **Check**: health, updates and Docker, as a [scheduled check](#scheduled-checks) does, for every
   server of the workflow.

The chain holds for each server by itself:

- A server whose **snapshot could not be taken gets no updates**. The other servers carry on, and
  the report says why: the server is not a guest of a connected Proxmox server, the action token
  lacks `VM.Snapshot`, the storage cannot take snapshots, or the task failed in Proxmox.
- **A guest that Proxmox cannot snapshot** is named before anything runs: the form and the
  workflow's card say which servers will be skipped, why, and what to do. It is usually a
  container whose disk is on storage without snapshot support (a directory or plain LVM) or that
  has a bind mount, or a virtual machine with a raw disk on such storage. Move the disk to ZFS,
  LVM-thin, Btrfs or Ceph storage, or have the workflow take a backup instead (next point).
  IBRAMENU asks Proxmox whether a snapshot is possible; if Proxmox does not say, the report
  explains it after the run.
- **A backup instead of a snapshot**: under "Before anything is changed, take", choose a
  snapshot, a backup, or a snapshot with a backup where Proxmox can't take one. A backup goes to
  the storage you choose, which can be any storage in Proxmox that allows backups, such as a
  Proxmox Backup Server. The same rule holds: a server whose backup fails gets no updates.
  - A backup is a full copy, so it takes far longer than a snapshot, and the workflow waits for it.
  - The guest keeps running. A container that can't be snapshotted is paused for a moment while
    Proxmox copies it, and bind mounts are never part of a container's backup.
  - The action token needs `VM.Backup`, and `Datastore.AllocateSpace` on the storage, which
    "Control guests" includes.
  - **IBRAMENU never deletes a backup**, so every run adds one for each server. Let a backup job
    in Proxmox, or a prune job on the Proxmox Backup Server, clear out old ones.
- A workflow **never rolls a server back** and never restarts one. The report names each snapshot.
  If the updates broke something, roll back on the Proxmox page, where it asks for your password.
  An app update is undone on the Apps page.
- **Snapshots to keep**: snapshots take up space as a server changes, so a workflow deletes its own
  older ones on each guest and keeps the latest ones, two unless you choose otherwise. It never
  deletes a snapshot that it did not take. You can also have it keep them all.
  A snapshot counts as its own when its name has the number of one of this workflow's runs and it
  was taken during that run. One that is only named like them is left alone, and the report names
  it, so that you can delete it on the Proxmox page. That can happen with snapshots of a workflow
  that was removed in a version before 3.0.0-preview.3, and after an older backup of IBRAMENU
  was restored. If the clocks of IBRAMENU and of the Proxmox server differ by more than 15
  minutes, a workflow can't tell its snapshots apart and leaves them all.

Like a patch window, a workflow changes servers, so:

- It is saved **turned off**, and so is one that you change. **Turn on** asks for your password.
- **Run now** works whether it is on or off, and asks for your password too.
- It only installs updates on servers whose own policy file says `"system": "manage"`.
- **IBRAMENU was not running** at the planned time: the workflow still starts up to an hour late.
  Later than that, the result is "Missed" and it waits for the next day you chose.
- **IBRAMENU restarts** during a run: it goes on where it was. It takes no snapshot twice and
  starts no second patch run.
- **You remove it, or turn it off** while a run that started by itself is under way: it stops
  after the server that is being patched, and skips the check.
- **Another patch run is under way**: it waits up to two hours, then reports that its updates were
  not installed.

### App updates on a schedule

> Not tried on a real server yet. The update and the undo behind it have run against real Docker
> with a real app in the project's tests, but a whole scheduled run has only run in tests and
> the demo.

The step **Update apps** does what the **Update** button on the [Apps page](apps.md) does, for
every app that shows "update available" on the workflow's servers. To update apps and nothing
else, add a workflow with only this step. A new workflow leaves it out until you tick it.

- **One app at a time, each with a restore point.** The server's agent checks the update, stops
  the app, copies its data, updates it and waits until it answers. The report names each app and
  its old and new image.
- **Undo is yours.** The workflow never undoes an update that went through. If an app misbehaves
  afterwards, press **Undo update** on the Apps page: it puts the earlier version, settings and
  data back. The two newest restore points of each app are kept.
- **An update that fails is put back by the agent**, as on the Apps page. The workflow then stops
  updating apps on that server, because the same may be wrong for the next one, and the other
  servers carry on. The report says which app failed and how many were skipped.
- **When an update shows up.** A new version of an app comes with a new version of IBRAMENU, and
  the server's agent must be of that version too. Until the agent is updated, the app's card says
  "update available once the agent is updated", and the report says the same.
- **What it leaves to you**, with a line in the report:
  - An app whose recipe says to update it by hand: Authentik and Nextcloud, which must be
    upgraded one version at a time, and Immich, whose release notes are to be read before a major
    version. Other apps are updated also when their recipe has a note.
  - An app that keeps data in a Docker volume, which a restore point doesn't cover, unless this
    run took a snapshot or backup of the server first.
  - An app whose check doesn't pass, for example because the disk has no room for the copy of
    its data.
- It only updates apps on servers whose policy file says `"docker": "manage"`.
- With **Snapshot or backup** in the same workflow, a server without a snapshot gets no app
  updates either.
- **Another change is under way on the server**: it waits up to ten minutes, then reports that
  the apps weren't updated.
- **IBRAMENU restarts** during a run: it follows the update that was under way to its end and asks
  for none twice.
- It updates what the catalogue has. It doesn't pull newer images for other containers: the
  Docker section of a check reports those.

While it runs, the page says which step it is at. The report lists each server with its snapshot,
its updates and what the check found. Alerts for "a patch window or workflow has a problem" tell
you when one failed, was missed or left something to look at.

Which guest a Linux server is, IBRAMENU remembers from the first time the two had the same
hardware address of a network card. A server that later reports another guest's address is not
believed: the workflow takes no snapshot or backup for it, leaves it out, and says in the report
that an administrator has to confirm the guest.
[Which guest a server is](linux-servers.md#which-guest-a-server-is)
