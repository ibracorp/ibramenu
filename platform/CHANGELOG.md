# What changed in IBRAMENU 3

The newest version is at the top. Versions are numbered `3.0.0-preview.1`, `3.0.0-preview.2` and
so on until `3.0.0`. Each published version also has a page under
[Releases](https://github.com/ibracorp/ibramenu/releases). IBRAMENU 2 has its own list in the
[CHANGELOG at the top of the repository](https://github.com/ibracorp/ibramenu/blob/main/CHANGELOG.md).

A pull request that changes what people see or do adds a line under **Not released yet**, in
words a user would understand. See [Work on IBRAMENU](docs/develop.md).

## Not released yet

## 3.0.0-preview.3

2 January 2027. The third early preview. Back up before you update: [Update](docs/update.md).

### New

- **One page says what is proven.** [What is proven](docs/proven.md) lists every feature with
  how it is checked automatically and what happened on real machines, and says "No" where
  nobody has seen it work there. It replaces the sentences about what was tried that were spread
  over the guide and did not always agree.
- **A release is complete before it is public.** The image and the packages of a version are
  now built and tested before its release appears, so an update right after an announcement
  no longer finds the version before. Each release is also tried as an update from the one
  before, with a real agent, and back again. [Update](docs/update.md)
- **Stop what runs too long.** A create run has a Stop button while it is under way, and a
  running backup, restore or template download has one under "Latest actions" and on the
  Activity page. Each asks first. A stopped create run keeps what was finished, and you can go
  on from the stopped step, keep the guest or have it removed. Proxmox clears away a half-made
  backup file or a half-restored guest. [Create](docs/create.md), [Proxmox](docs/proxmox.md#stop-a-backup-a-restore-or-a-download)
- **QEMU guest agent for new virtual machines.** A tick box on the Create form, on unless you
  turn it off. IBRAMENU turns the setting on in Proxmox and, when it sets the server up, installs
  the agent too. Proxmox then shows the machine's addresses, shuts it down cleanly and pauses its
  disks for a backup. A machine with an address from DHCP is still asked for once, unless its
  template already brings the agent. [Create](docs/create.md)
- **A console password for a new container**, optional, like a virtual machine's. It is root's
  password on the container's console in Proxmox. [Create](docs/create.md)
- **Confirm a new certificate where the server is listed.** Proxmox renews its own certificate
  from time to time, and until now the only way on was to remove the server and add it again,
  which lost its tokens and settings. An administrator now compares the new fingerprint and
  confirms it with their password, on the Proxmox page and on the Backup Server page.
  [Proxmox](docs/proxmox.md#when-a-servers-certificate-changes)
- **Choose where an app can be opened from.** An app's port used to be open on every address
  its server has. The form of each app now has **Where it can be opened from**: every address,
  one of the server's addresses, or only the server itself. On a rented server with Tailscale,
  choose the Tailscale address and the app is gone from the public one. Behind a reverse proxy
  on the same server, choose the server itself. You can change it later under **Change**.
  Several apps installed in one go still start on every address.
  [Keep an app to one address](docs/apps.md#keep-an-app-to-one-address)
- **First steps stay with the app.** What to do straight after installing, such as a starting
  password to change, is now on each installed app's tile under **First steps**, not only on
  the install form.
- **qBittorrent opens a port for incoming connections**, 6881 unless you choose another, so
  other peers can connect and downloads and seeding reach full speed. Forward it on your
  router. An installed qBittorrent gets it with its next update.
- **Every disk of a Linux server is shown and watched.** Until now IBRAMENU saw only the disk a
  server starts from. A server's tile now lists each disk of its own, such as one for `/var` or
  for your media, and the alert "A disk is nearly full", the scheduled check and Home cover
  them all. A disk that has almost no room left for new files is reported too, which used to
  look like a disk with space free on which nothing could be saved. A patch run also checks the
  disk that holds `/var` before it installs. Network shares are left out. This needs the agent
  of this version. [Alerts](docs/alerts.md)
- **An alert when an app stops working.** An app from the catalogue that worked and whose
  container has stopped, or that no longer answers, is reported after three minutes, and again
  when it works. Until now you only heard of it from a scheduled check. An app that you just
  changed or stopped from IBRAMENU says nothing. Places that were told about everything get the
  new alert by themselves. It needs the agent of this version. [Alerts](docs/alerts.md)
- **Remove unused images.** Old images pile up with every update. The list of images on a
  server now says how many nothing uses, and one button removes them after showing exactly
  which. Containers, volumes and the images that an app's restore point goes back to are never
  touched. [Remove unused images](docs/docker.md#remove-unused-images)
- **A change that got lost no longer blocks its server for 70 minutes.** If the agent or the
  server was restarted while a change ran, or the change never arrived, the server used to
  stay "busy" for 70 minutes, and a patch run waited with it. The agent now says which changes
  it is working on each time it calls, so such a change ends as "Outcome unknown" about a minute
  later and the server is free again. An agent update whose answer got lost now counts as done
  when the new version calls. Needs the agent of this version.
  [Install updates](docs/linux-servers.md#install-updates-and-restart-a-service)
- **A clone of a server is noticed.** A cloned guest, or a backup restored beside the original,
  has the same agent key as the original, so IBRAMENU saw one server and a change could land on
  either machine. The server's tile now says "Two machines are using this server's key", no
  change is sent to either, and the tile says how to give the copy its own identity.
  [A clone or a restored copy](docs/linux-servers.md#a-clone-or-a-restored-copy-of-a-server)
- **Restarting the agent no longer breaks a package install.** Updates are now installed
  outside the agent's own service, so they carry on when the agent is restarted or replaced.
  And when an install was interrupted all the same, **Updates** says so and offers **Finish the
  interrupted install**, which repairs it without a shell on the server. Before, such a server
  listed its updates as usual and every install failed.
- **One command changes what a server allows.** `ibramenu-agent allow docker=manage`, run on the
  server as root, replaces editing `/etc/ibramenu-agent/policy.json` by hand. It checks before it
  writes. The pages show the command where they used to show JSON to edit. And a typing mistake
  in that file no longer looks like "everything is off" with no reason: the server's tile says
  that the file can't be used, and why.
  [Change what a server allows](docs/linux-servers.md#change-what-a-server-allows)
- **IBRAMENU can move without removing every server.** `ibramenu-agent server
  https://NEW-ADDRESS:8443` tells a server where IBRAMENU is now. The server keeps its entry,
  its history and its apps. [If IBRAMENU's address changes](docs/linux-servers.md#if-ibramenus-address-changes)
- **"Updated" no longer covers a container that keeps crashing.** After an update of a
  project's images, IBRAMENU looks at its containers 20 seconds later. If one keeps restarting,
  has stopped with an error or fails its health check, the update is shown as failed, with the
  container's name. [Docker](docs/docker.md)

### Changed

- **Home shows how the night went.** A new section, "Last 24 hours", lists each scheduled check,
  patch window and workflow that ran, is still running or was missed, with how it ended and a
  link to its report, and the scheduled backup of IBRAMENU itself. Before, Home only named the
  last check. A failed backup of IBRAMENU stays there until the next one works, and a planned
  backup that is two hours late shows as overdue. [The home page](docs/first-setup.md#the-home-page)
- **Scheduled app updates skip three apps, not twenty.** A workflow used to leave every app
  with a note in its recipe to you, and most of those notes were about the first start, not
  about updates. Now only apps marked as updated by hand are left: Authentik, Nextcloud and
  Immich. If you turned on "Update apps", the next run updates the others too.
  [Workflows](docs/maintenance.md)
- **A corrected word in a recipe is no longer an update.** "Update available" now appears only
  when an app would run something else: a newer version or another setting. And an update that
  keeps the app's version doesn't stop the app to copy its data.
- **Every app shows "update available" once after this version**, because each recipe gained
  the setting for its address. The app stays on every address, and where its version stays
  the same, the update copies no data. [When an app has an update](docs/apps.md#when-an-app-has-an-update)
- **Code Server and Vaultwarden say how to read their generated password**: the first steps
  give the command to run on the server.
- **ClamAV is no longer offered on ARM servers.** Its image only exists for Intel and AMD
  processors, so the install passed the check and then failed at the download.
- **The result of a press is shown where you pressed.** Restarting, shutting down, stopping or
  starting a guest on the Proxmox page now says "Restarting…" and then "Restarted" in the
  guest's own row, under its buttons, and a failure is shown there too, with the reason. Before,
  it was only a line in "Latest actions" under the whole table. A server's tile says the same
  right under its Power button. The line stays until you dismiss it or do the next thing. Other
  pages follow.
- **The keyboard keeps its place.** The question before a reboot, a shut down or a stop takes
  the focus when it opens, Escape answers "Cancel", and afterwards the focus is back on the
  button you pressed, instead of at the top of the page. In the Power menu and the theme menu,
  the arrow keys, Home and End move through the choices.
- **Every form checks its fields the same way.** A field says what is wrong under itself as soon
  as you leave it, in plain words: "Use at least 12 characters. That's 5 so far.", "The two
  passwords don't match.", "Enter a number from 1 to 60.". Before, most forms showed the
  browser's own bubble, or only answered after the button was pressed. A form with something
  wrong in it isn't sent, and the first such field gets the focus.
- **Time zones are chosen from a list** on Maintenance and for scheduled backups, starting with
  the zone of your own device. Nobody has to type "Australia/Sydney" exactly any more.
- **On a phone, the Proxmox page starts with your guests.** Each guest is a short card with its
  name, state, use and power buttons, about a third as tall as before. "More" shows the rest of
  the card, with Snapshots, Backups and Resize. Nodes, storage and graphs are folded under the
  guests. [The menu, and IBRAMENU on a phone](docs/first-setup.md#the-menu-and-ibramenu-on-a-phone)
- **More actions say how they went, where you pressed.** A snapshot or a backup says "Snapshot
  taken" or why it failed inside its panel. Adding or changing a schedule says so where the form
  was. A schedule's card asks one thing at a time: opening "Remove" closes "Change". The
  questions before removing a server, an alert place or a schedule, restarting a service,
  installing updates and updating containers keep the keyboard's place as well.
- **Questions that ask for your password work the same way as every other question.** Running
  a schedule now, turning on a patch window or a workflow, rolling back to or deleting a
  snapshot, deleting a guest that a create run made, and removing a person: each takes the
  focus when it opens, Escape answers "Cancel", an empty or wrong field says so under itself,
  and the focus goes back to the button you pressed.
- **The Apps page asks its questions the same way, and shows you the app you just installed.**
  Removing an app, undoing an update and installing several apps take the focus when they
  open, Escape answers "Cancel", and the focus goes back to the button you pressed. An app's
  settings are checked in the form, so a port that can't be one says so under its field
  before the server is asked. When an install finishes, the page moves to the new app's tile
  and marks it, unless you have opened another form in the meantime.
- Building IBRAMENU from the code now uses Node.js 26. The image and the packages are built
  with it too. Nothing changes for an installed IBRAMENU, because Node.js is only used to
  build the web interface.

### Fixed

- **The agent's root commands follow no link in the agent's own folder.** When a server is
  added, the command hands the agent's key and address file to the agent's unprivileged user.
  It did so by name, so a program already running as that user could, at that moment, have put
  a link there and been handed another file of the server. The files are now handed over
  through the open file, and the folder last. Nothing to do on servers that are already added.
- **A scheduled backup of IBRAMENU is read back before it is kept.** Until now nothing opened a
  backup after it was written, so a file that a full or faulty disk had damaged looked like a
  good one until the day you needed it. Each new backup is now opened with the saved password
  and checked the way a restore would check it. One that doesn't pass is deleted and reported as
  failed. [Scheduled backups](docs/backup.md#scheduled-backups)
- **A planned backup that fails is tried again the same day,** after 15 minutes and again an
  hour later. Before, the next try was at the next planned time: with a weekly plan, a share
  that was away for a minute cost a week. You get an alert at the first failure, and another
  when a later try worked or when all three failed.
- **A run that hangs no longer stops its schedule quietly.** While a workflow waited for a stuck
  task in Proxmox, each of its next runs was skipped without a word, for up to a day. A workflow
  that is still running after 6 hours, a patch window 2 hours after its window closed and a
  check after an hour now send an alert, once, and show in red on Home and on the Maintenance
  page. Nothing is stopped. [When a run hangs](docs/maintenance.md#when-a-run-hangs)
- **A patch run notices containers that don't come back.** An update of Docker restarts every
  container, and a run used to call the server healthy as long as no service had failed. It now
  notes which containers ran before the updates and stops at a server where one of them is gone,
  not running or unhealthy two minutes later, or has had to be started again by Docker since.
  That last part needs the agent of this version, which counts those restarts.
  [Patch several servers in a row](docs/linux-servers.md#patch-several-servers-in-a-row)
- **A node that can't check for updates says so.** A new Proxmox node without a subscription
  has the enterprise repository turned on, so its daily check for updates fails and its list
  stays empty. Home showed that as "0 pending updates". It now says that the node can't check,
  why, and where in Proxmox to change it, and a scheduled check marks it as needing attention.
  [Proxmox](docs/proxmox.md#a-node-that-cant-check-for-updates)
- **"Last backup" no longer forgets last night's backup.** It was read from a list in which
  Proxmox keeps only the 25 newest finished tasks of each node, of every kind, so on a busy day
  a backup looked days old, or missing. It is now read from each node's own history, eight days
  back. A failed backup is reported on Home for three days.
- **A new virtual machine keeps its template's firewall and VLAN settings.** The network card of
  the copy was written anew with only its model and network, which dropped the template's
  firewall switch, VLAN tag and MTU. Only the network changes now, and the form says what is kept.
- **A restored copy no longer starts by itself at the node's next reboot.** Proxmox gives a
  restored guest every setting of the original, "Start at boot" included, so after a reboot both
  ran side by side with the same name and, if static, the same address. IBRAMENU turns "Start at
  boot" off for the copy and says so. [Proxmox](docs/proxmox.md#start-stop-snapshot-and-back-up-guests)
- **A schedule can no longer change a server that nobody chose for it.** When the newest Linux
  server was removed, the next server that was added got its number, and with it a place in the
  patch windows, workflows and checks that had named the removed one. Numbers of servers,
  schedules and Proxmox connections are now given out only once, and removing a server takes it
  out of its schedules. A schedule that is left with no server is turned off and says so on its
  card. The update does the same for servers that were removed earlier, and lists what it changed
  in the audit log. [When a server is removed](docs/maintenance.md#when-a-server-is-removed)
- **A workflow only deletes snapshots that it took itself.** A new workflow could get the number
  of a removed one and then delete that one's snapshots down to its own "keep" count. A snapshot
  that is only named like a workflow's is now left alone and named in the report.
  [Workflows](docs/maintenance.md#workflows)
- **A schedule whose chosen servers are gone no longer ends as "OK".** Its result is "Needs
  attention" and says how many servers are missing, so an alert is sent.
- **A backup job that is turned off no longer counts as cover.** Proxmox counts a guest as
  covered when any backup job lists it, also a job that is turned off. IBRAMENU now shows such a
  guest as "Backup job is off" on the Proxmox page, and counts it as not backed up on Home, in
  the scheduled check and when a new guest is created.
- **The guest that IBRAMENU itself runs in is protected.** The Proxmox page marks it "IBRAMENU
  runs here". Shut down, Stop and Restart warn that IBRAMENU goes offline with it. Rolling it
  back, or backing it up with the guest stopped, is refused, because IBRAMENU would stop halfway.
  [Proxmox](docs/proxmox.md)
- **Installing an app now tells you what to do first.** Starting passwords, "the first person
  to open it becomes its administrator" and where to find a generated password used to show
  only before an update, or not at all. They now show on the install form, and under each app
  when several are installed in one go.
- **A warning before an app is opened to the internet.** Docker opens an app's port on every
  address of the server. When the server's address is one on the internet, the check before an
  install now says so in red, and says when the app has no sign-in or lets the first visitor
  become its administrator. On a private address it says who on your network can reach such an
  app. IBRAMENU only knows one IPv4 address of the server and can't see a router or firewall in
  front of it, so it never says that an app can't be reached. The same warning shows before
  several apps or a bundle are installed, and in the review of a new server with apps.
  [Who can reach an app](docs/apps.md#who-can-reach-an-app)
- **A patch run no longer fails right after IBRAMENU starts.** After an update of IBRAMENU or a
  reboot of its machine, the first look called every server offline, so a patch run stopped at
  a healthy server, and a change that a server had finished was marked "never reported". Servers
  now get up to about five minutes to find IBRAMENU again before anything is judged, and
  scheduled runs wait for them. [Patch runs](docs/linux-servers.md#patch-several-servers-in-a-row)
- **IBRAMENU no longer carries on with old work after a long time off or a restore.** A workflow
  or patch run that was under way when IBRAMENU stopped used to go on whenever it started again,
  also days later, and also after a backup from that moment was restored. Now, after more than
  an hour off, or after any restore, what was running is ended and says why. Home lists it for
  three days, and the audit log has a line for each and for the restore itself.
  [When IBRAMENU itself was off](docs/maintenance.md#when-ibramenu-itself-was-off)
- **One fault in a background task no longer stops IBRAMENU.** A crash in, say, the usage graphs
  or a scheduled run ended the whole program, and could do so again at every start. It is now
  written to the log, and everything else carries on.
  [Something else](docs/troubleshooting.md#something-else)
- **A run that IBRAMENU can't work on no longer blocks the others.** If a patch run, an update of
  all agents, an install of several apps, a new guest, a job in Proxmox or an alert makes IBRAMENU
  run into a fault of its own three times in a row, it is ended as failed and says so. Before,
  it was tried for good and held up everything of its kind.
  [Something else](docs/troubleshooting.md#something-else)
- **A server is no longer turned off in the middle of installing updates.** Shut down, Restart,
  Stop and a stop-mode backup through Proxmox were offered while IBRAMENU was installing updates
  on that guest, which can leave its package manager broken. IBRAMENU now refuses them until
  the install has finished, from the server's tile, the Proxmox page, a workflow and a schedule.
  [Reboot, shut down and start a server](docs/linux-servers.md#reboot-shut-down-and-start-a-server)
- **Very many updates at once no longer block a server.** A request of more than about 1,000
  packages was too long for the agent, which dropped it without an answer, so the server stayed
  "busy" for 70 minutes with nothing happening. IBRAMENU now says at once that it is too many
  and asks you to install about 500 at a time.
  [Install updates](docs/linux-servers.md#install-updates-and-restart-a-service)
- **Alerts survive an outage.** An alert that couldn't be sent was given up after about 12
  minutes, so a night without internet lost every alert raised in it. IBRAMENU now keeps trying
  for a day, with waits that grow to half an hour. An alert that arrives more than 15 minutes
  late says when it happened, and the Home page says when alerts are waiting or couldn't be
  sent. [Alerts](docs/alerts.md)
- **Finished messages no longer show a loading ring.** "Your password has been changed", "Test
  sent", the result of a resize and other messages about something that was over had a ring
  beside them that turned for ever, as if IBRAMENU were still working.

### Security

- **The install commands download from a release.** The guide's commands for `install.sh`,
  `proxmox-install.sh` and `compose.yaml` used to fetch the newest code of the `v3` branch. They
  now name a published version, and from this version on the three files are attached to each
  release and listed in its `SHA256SUMS`. A change to them reaches you only with a release.
  [Install](docs/install.md)
- **Watchtower leaves IBRAMENU alone.** On a server where Watchtower runs, which IBRAMENU 2
  could install, a new preview used to install itself in the night, without a backup. The image
  and `compose.yaml` now carry the label that tells Watchtower to skip IBRAMENU. Older previews
  have no label, so Watchtower may have brought you to this version by itself. From here on it
  no longer does. [Update](docs/update.md#if-you-run-watchtower)
- **A Linux server can no longer pass itself off as another Proxmox guest.** Which guest a server
  is was worked out anew each time from the network address that the server itself reports. A
  server that someone took over could report a neighbour's address, and a workflow's snapshot or
  backup, or a shutdown from its tile, would have landed on the neighbour. IBRAMENU now remembers
  the first match. When a server starts to match another guest, or claims one that is linked
  already, its tile and Home ask an administrator, and nothing is done to a guest for that server
  until the answer. You also see the question after you restored a guest as a new one.
  [Which guest a server is](docs/linux-servers.md#which-guest-a-server-is)
- **Password guessing from many addresses is slowed down.** Wrong passwords were only counted
  per address. They are now also counted per account: after 20 within an hour, tries from
  addresses that never signed in to that account share one try a minute. Where you signed in
  before, nothing changes for you. A new alert, "Someone may be guessing a password", tells you,
  and places that were told about everything get it without a change.
  [How sign-in works](docs/how-it-works.md)
- **Refused requests can no longer fill the audit log.** Past 20 refused requests of one account
  in ten minutes, one line says that more follow.

### Update notes

- Update the agents after updating IBRAMENU: **Linux servers**, **Update all agents**. Most of
  what is new on a server needs the new agent. [Update the agent](docs/linux-servers.md#update-the-agent)
- Every app from an earlier preview shows "update available" once, because each recipe gained
  its first steps. Updating restarts the app as any update does.
- A schedule whose servers were all removed earlier is turned off by the update and says so on
  its card. The audit log lists what the update changed.
- Scheduled app updates now include 17 more apps. Authentik, Immich and Nextcloud are still
  left for you to update by hand.
- Nothing needs downloading again: your `compose.yaml` keeps working.

## 3.0.0-preview.2

1 January 2027. The second early preview. Back up before you update: [Update](docs/update.md).

### New

- **Update all agents with one button.** The Linux servers page says how many agents are out of
  date and updates them one server at a time, stopping if one fails. Servers it can't update are
  listed with what to do, and Home shows a line when agents are out of date. Agents still never
  update by themselves. [Update the agent](docs/linux-servers.md#update-the-agent)
- **Set up a server with its apps in one go.** When you create a server and have Docker
  installed, you can pick a bundle, such as a media server, or single apps, and IBRAMENU installs
  them once Docker is ready. **Install several apps** on the Apps page does the same on a server
  you already have. Apps are installed one after the other with their default settings. If one
  fails, the others still go ahead, and the page says which one failed and why. Not yet tried on
  a real Proxmox server. [Apps](docs/apps.md#install-several-apps-at-once),
  [Create](docs/create.md#install-apps-on-the-new-server)
- **Docker for a server you add yourself.** Tick **Also install Docker** when you add a Linux
  server, and the same command installs Docker and lets IBRAMENU manage it. A server that was
  added without Docker shows the command to install it, under **Docker**.
  [Linux servers](docs/linux-servers.md#install-docker-with-the-agent)

- **Light or dark, your choice.** A button in the bar at the top, and on the sign-in page,
  switches between **Light**, **Dark** and **Match my device**. Each browser remembers its own
  choice, so a phone can be dark while a PC stays light.
  [Light or dark](docs/first-setup.md#light-or-dark)
- **Update apps on a schedule.** A workflow has a new step, **Update apps**, which can also run
  alone: it updates every catalogue app that has an update ready, one at a time, each with a
  restore point first, and the report names what changed. Undo an update on the Apps page.
  [App updates on a schedule](docs/maintenance.md#app-updates-on-a-schedule)
- **An app update that waits for the agent says so.** The app's card used to show nothing when
  IBRAMENU had a newer version of an app and the server's agent did not. It now says "update
  available once the agent is updated".
- **IBRAMENU backs itself up on a schedule.** Choose the days, the time and how many backups to
  keep on the Backup tab. Each backup is encrypted, can be downloaded from the page, and an alert
  tells you if one fails. The page warns while the backups are on the same disk as IBRAMENU, and
  `IBRAMENU_BACKUP_DIR` saves them to another disk or a network share.
  [Scheduled backups](docs/backup.md#scheduled-backups)
- **Pending updates of Proxmox itself.** Home and the scheduled check show how many updates are
  pending on each Proxmox node. IBRAMENU only shows them: you install them in Proxmox. On Proxmox
  VE older than 9.2.31 it says that it can't see them, because those versions hide the list from
  a read-only account. [Pending updates of Proxmox itself](docs/proxmox.md#pending-updates-of-proxmox-itself)
- **Install IBRAMENU on your phone like an app.** Add it to the home screen of an iPhone, an iPad
  or an Android phone: it gets its own icon and opens full screen. It also installs from Chrome
  and Edge on a computer. [Install it on your phone](docs/first-setup.md#install-it-on-your-phone)
- **A guide for reaching IBRAMENU away from home,** with Tailscale or behind a reverse proxy.
  [Reach IBRAMENU away from home](docs/away-from-home.md)
- **A Help page,** under Settings and at the foot of every page: links to report a problem,
  suggest an idea, request an app and ask on Discord, and a new guide page for the common
  problems. [When something goes wrong](docs/troubleshooting.md)
- **A diagnostics file for problem reports.** It holds versions, counts and states, and no names,
  addresses, tokens, passwords or logs, so it is safe to post. You see the whole file before
  you download it, and IBRAMENU sends it nowhere.
  [The diagnostics file](docs/troubleshooting.md#the-diagnostics-file)
- **Proxmox VE 9 is the supported version.** Proxmox VE 8 has reached its end of life and is not
  tested any more.
- **Search everything from one place.** Ctrl+K (⌘K on a Mac), "/" or the magnifying glass in the
  bar opens one box that finds every guest, server, Docker container, app and page, and starts
  common actions such as "Create a VM or container", "Pending updates on media" or "Open Sonarr".
  "Reboot media" only opens the page's question: nothing changes a server straight from the
  search, and you find only what your role allows. [Search everything](docs/first-setup.md#search-everything)
- **Lists remember how you left them, and tables sort by column.** Search words, filters and the
  sorting stay while you look at other pages. Press a column heading to sort by it.
  [Lists remember how you left them](docs/first-setup.md#lists-remember-how-you-left-them)
- **A demo you can put on a website.** `ibramenu public-demo` gives every visitor a demo of their
  own with made-up servers. It resets after 30 minutes, limits how many run at once, and shows
  when it is busy. [Host a public demo](docs/public-demo.md)
- **Install on Proxmox with one command.** A short script for the node's shell creates a small
  container and installs IBRAMENU in it. It shows what it will create and asks first, never
  changes a guest that exists, and removes its container again if a step fails. It also updates
  IBRAMENU later. Not tried on a real node yet.
  [Install](docs/install.md#on-proxmox-with-one-command)
- **Install without Docker.** One script installs IBRAMENU as a service on Debian or Ubuntu from
  a ready-made package, updates it and removes it. Nothing to build.
  [Install](docs/install.md#without-docker)
- **A notice when a new version is out,** for administrators, with a link to the release notes.
  IBRAMENU reads the public list of releases from GitHub once a day and sends nothing about your
  installation. `IBRAMENU_UPDATE_CHECK=off` turns it off. [Update](docs/update.md)
- **A guide for moving from IBRAMENU 2,** one app at a time. [Moving from IBRAMENU 2](docs/moving-from-2.md)
- **HTTPS built in.** The web interface encrypts itself with a certificate it makes, or with your
  own. An old `http://` address is sent on to `https://` on the same port.
  [Who can open it, and HTTPS](docs/https.md)
- **Tidier, more compact pages.** Linux servers and installed apps are tiles beside each other
  instead of blocks down the page, so the app catalogue is no longer a long scroll away. The
  forms that add a Linux server, connect a Proxmox server or connect a backup server open from
  a button beside the page's heading. A server's lesser details are behind "Details", each
  Proxmox guest takes one short row from a 1280-pixel screen, and the Maintenance and Account
  pages use the width of the screen. The buttons that add an alert channel or a person sit
  beside their heading, and on a phone a card's buttons go under its name instead of squeezing it.
- **Reboot, shut down and start a Linux server from its tile.** A guest of a connected Proxmox
  server goes through Proxmox. Any other server is rebooted or shut down by its agent, which
  needs `system` set to `manage` and the agent of this version. A server that needs a reboot has
  a Reboot now button beside the message, and the Home page links straight to it.
  [Linux servers](docs/linux-servers.md#reboot-shut-down-and-start-a-server)
- **Download container templates on the Create page.** "Download a template" under the Template
  field lists what Proxmox offers, such as Debian, Ubuntu and Alpine, and downloads the one you
  pick to the node. It needs one optional privilege, and the page shows the command that adds it.
  [Download a container template](docs/create.md#download-a-container-template)
- **Change a guest's processor, memory and disk.** "Resize" on a guest of a Proxmox server sets
  its CPU cores and memory and grows its disk. The panel says when the change waits for a
  restart. A disk can only grow and that can't be undone, so growing one asks for the guest's
  name and your password. It needs "Create guests" to be on, and an admin.
  [Resize a guest](docs/proxmox.md#resize-a-guest)
- **Proxmox tags and a link to Proxmox.** A guest's tags from Proxmox are shown after its name.
  Press a tag, or pick one above the table, to see only the guests that have it; the search finds
  tags too. A guest's ID and a node's name open their page in the Proxmox web interface in a new
  tab. [Tags and the link to Proxmox](docs/proxmox.md#tags-and-the-link-to-proxmox)
- **Search and filters above the long tables.** Show only virtual machines or only containers on
  a Proxmox server, pick a status, or type part of a name, an ID or a node. The same search is
  on Docker containers, images, networks and volumes, pending updates, the Activity page and the
  backups on a Proxmox Backup Server.
- **Home page** with the health of every server, pending updates and backups at a glance.
- **Demo mode** with made-up servers: `docker run --rm -p 8090:8090 ghcr.io/ibracorp/ibramenu:preview demo`.
- **Alerts** on Discord or by email when a server stops responding, a backup fails or a
  scheduled run finds a problem.
- **Alerts on your phone.** Send alerts as a push notification through ntfy, as a message from
  a Telegram bot of your own, or to a webhook, which covers Home Assistant, Gotify, Slack and
  anything else that takes a POST. The page walks you through each one, suggests an ntfy topic
  that is hard to guess and finds your Telegram chat for you. [Alerts](docs/alerts.md)
- **More to be alerted about:** a Proxmox guest that stopped by itself, a disk or storage that
  is nearly full, your own HTTPS certificate two weeks before it runs out, and a new IBRAMENU
  version. Places you already added don't get these until you tick them under Change.
- **A weekly summary** of what needs attention, pending updates, backups and the week's alerts,
  on the day and time you choose.
- **A link back in each alert** to the page in IBRAMENU that shows more. IBRAMENU takes its
  address from the browser that adds the first place, and you can change it on the Alerts page.
- **Restore a Proxmox backup** as a new guest.
- **Undo an app update.** Before an update, IBRAMENU saves a restore point with the app's
  version, settings and data.
- **Back up and restore IBRAMENU itself** from the web page, as one encrypted file, also when
  setting up a new machine.
- **Usage graphs:** a week of CPU, memory and disk history for Proxmox and Linux servers.
- **Proxmox Backup Server page:** datastores, verification, jobs and failed tasks. Read-only.
- **Workflows:** a snapshot, updates and a check on each server in a row, with one report.
- **People and roles:** viewers, operators and administrators.
- **A first-run tour** and a "Getting started" list on the home page.

- **Old history is cleared:** finished actions after 90 days and the audit log after a year.
  [Settings](docs/settings.md) change how long.
- **A copy of the database is kept before an update changes it,** as a way back.
  [Update](docs/update.md#go-back-to-the-version-before)

- **Made for phones too:** a menu at the bottom of the screen and tables as cards. Servers and
  reports have addresses of their own.
- **24 more apps in the catalogue,** chosen from what people who run a homelab use most. Photos,
  files and documents: Immich, Nextcloud, Paperless-ngx, Syncthing. Media: Audiobookshelf,
  Navidrome, Kavita, Calibre-Web, Bazarr, FlareSolverr, Tdarr, MeTube. Home: Home Assistant,
  Mealie, Actual Budget. Tools: Homepage, Stirling PDF, Gitea, SearXNG, ntfy, Grafana,
  Changedetection. AI on your own server: Ollama and Open WebUI. [Apps](docs/apps.md)
- **Request an app.** The catalogue has a link to ask for an app that is missing, also when a
  search finds nothing, and to vote for apps others asked for. [Apps](docs/apps.md#an-app-is-missing)

### Changed

- **Templates that can't start on your node are no longer offered.** Proxmox's list also holds
  container templates for ARM processors. "Download a template" and the Create form now leave
  them out: a container from one was created and then failed to start.
- A new guest that fails to start now shows the command that gives the reason, because Proxmox
  itself only says that the start failed.
- The one-command install on Proxmox keeps the Debian template on a storage that already has
  it, or on `local`, and no longer on the first storage by name, which could be a network share.
- **The Create form checks each field as you fill it in.** A name, an address without its
  `/24`, a gateway on another network or a key that isn't a public key is pointed out under the
  field itself, and no longer on the review screen.
- Setting up a new container needs a Debian or Ubuntu template. The form now says so for any
  other template, such as Alpine, where the run used to wait at "Install the IBRAMENU agent".
  While a run waits to sign in to a new server, that step now says what it's waiting for.
- After a resize, the panel says what the guest has now, as Proxmox reports it, or that the
  change didn't go through.

- The browser's tab shows IBRAMENU's icon. It was missing before.
- **Every copy of IBRAMENU now carries its licences.** "Licences" at the foot of each page opens
  the licences of the parts IBRAMENU is built with, and names the GPL (version 3 or later) and the
  rules for the IBRAMENU and IBRACORP names and logos. `ibramenu licences` prints them, and the
  packages hold them as files. The image's label now says "GPL-3.0-or-later", like the code
  always has.
  [Licence](README.md#licence)
- The menu has seven entries. Create and Backup Server are tabs under Proxmox, and Alerts and
  Backup are tabs under Settings.

- The guide is now a set of short pages in [docs](README.md#the-guide) instead of one long page.
- Adding or changing a person asks for the administrator's two-factor code as well as the password.
- The key help on the Create page covers every kind of SSH key.
- A new virtual machine that is set up as a server keeps its network connection after setup.
  It used to lose it until the machine was started again.
- **A guest's Backups panel now lists its backups on a real server.** Proxmox hides backups from
  a read-only account, so the panel used to say there were none.

### Security

- Browsers can be told to always use HTTPS (`IBRAMENU_HTTPS_ALWAYS`), with your own certificate.
- Three small fixes from a security check of the new features.
- **Sign out after a quiet period.** `IBRAMENU_SIGN_OUT_AFTER_MINUTES=30` signs people out after
  30 minutes without a click or a key, even while a page stays open. It is off unless you set it.
  [Settings](docs/settings.md)
- **Wrong passwords are on the Activity page,** in the audit log, with the address they came from.
- A second security check, of everything added since the first, found nothing serious. The
  public demo now counts an IPv6 network as one visitor, and only starts a demo from its own page.

### Update notes

- Moving from a build of the code to this version? Agents from a code build can't update
  themselves. Replace each one once with the command the Linux servers page shows under
  **Replace an agent by hand**. [Replace an agent by hand](docs/linux-servers.md#replace-an-agent-by-hand)
- IBRAMENU now answers over HTTPS. Your old address keeps working, and the browser warns once
  about the certificate. A reverse proxy in front keeps working.
- Download `compose.yaml` again to get the settings for HTTPS and the version check.
- Installed without Docker with the earlier by-hand steps? The install script takes that
  installation over and keeps its data.

## 3.0.0-preview.1

28 December 2026. The first early preview, published as a container image.

- **Proxmox:** connect a server with one command. Nodes, guests, storage and backup jobs, and
  what needs attention. Start, shut down, restart and stop guests. Snapshots and backups.
- **Create** a container or a virtual machine from a template, set up as a server that IBRAMENU
  manages, with Docker if you want.
- **Linux servers** (Debian and Ubuntu) through a small signed agent: system facts, services and
  logs, package updates that you approve, and patch runs over several servers.
- **Docker:** Compose projects, containers and their logs, images, networks and volumes.
- **Apps:** install, change and remove 33 apps from the catalogue, and take over apps that
  IBRAMENU 2 installed.
- **Maintenance:** scheduled checks with a report, and patch windows.
- **Sign-in:** one administrator, with optional two-factor codes and recovery codes.
