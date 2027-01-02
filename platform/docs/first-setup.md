# First setup

1. Open `https://<address of the machine>:8090` in your browser. The first time, the browser warns
   about the certificate that IBRAMENU made for itself: choose **Advanced** and continue. [HTTPS](https.md#https)
   has the details.
2. Enter the **setup code** from the log, and choose a name and a password. The code makes sure that
   nobody else on your network can claim your new installation. A new one is made at every start until there is an
   account.
3. Open **Proxmox** in the menu. Under "Connect a Proxmox server", which opens from **Connect a
   server** beside the heading once a server is connected, tick what IBRAMENU may do on the server and press "Show the
   command". Paste the command into the shell of your Proxmox node, as root. It sets up the
   accounts and prints a setup code.
4. Enter the address of the server and paste the setup code. IBRAMENU connects, and the code also
   tells it which certificate the server has, so there is nothing to compare by eye.

## The tour

The first time you sign in, a small panel in the corner offers a tour. It goes from page to page
and says in a sentence or two what each one is for, with the entries of the menu it is talking
about marked. It takes about a minute, the page behind it stays usable, and "Skip the tour" or the
Escape key closes it. On a new installation it ends with the two ways to connect your first
server.

After the tour, **Home** shows an administrator a list called "Getting started": connect a
server, turn on two-factor codes, schedule a regular check, set up alerts and download a backup of
IBRAMENU. Each line is ticked once it is really done, and "Hide this list" removes the list for good.

Everyone gets the tour once, also the people you add later. For a viewer or an operator it
leaves out what only an administrator can do, and it has no list afterwards. Accounts that
existed before an update that brought the tour don't get it by themselves. Anyone can take it
again under **Settings**, **Account**, "Take the tour".

## The menu, and IBRAMENU on a phone

The menu has seven entries: Home, Proxmox, Linux servers, Apps, Maintenance, Activity and
Settings. Pages that belong together share an entry and are tabs under the bar: **Proxmox** has
Servers, Create and Backup Server, and **Settings** has Account, Alerts, Backup and Help. **Help**
is also at the foot of every page: it leads to [When something goes wrong](troubleshooting.md),
to the forms for a problem, an idea or an app you miss, and to the diagnostics file.

On a phone or a tablet the menu is a bar at the bottom of the screen, within reach of a thumb. A
phone shows Home, Proxmox, Linux servers and Apps there, and **More** opens the rest. Tables turn
into cards, one for each row, with the buttons at a size for a finger, so nothing has to be
scrolled sideways. On the Proxmox page the guests come first, each as a short card with its name,
state and power buttons: **More** on a card shows the rest of it, with Snapshots, Backups and
Resize, and the nodes, storage and graphs are folded under the guests. Nothing needs to be
switched on for this: the page follows the width of the screen.

A server, what is open for it, and a report each have an address of their own, such as
`/linux/3/docker` or `/maintenance/report/12`. A reload comes back to the same place, and the
address can be bookmarked or sent to someone else who can sign in.

### Install it on your phone

IBRAMENU can sit on your phone's home screen with its own icon and open full screen, without the
browser's address bar. There is nothing to download from a store.

- **iPhone or iPad:** open IBRAMENU in Safari, tap **Share**, then **Add to Home Screen**.
- **Android:** open it in Chrome, tap the menu with three dots, then **Add to Home screen** and
  **Install**.
- **A computer:** Chrome and Edge show an install button at the end of the address bar.

On Android and on a computer, a full install needs a certificate that the browser trusts. With
the certificate IBRAMENU made for itself, the one the browser warned about, Chrome adds a
shortcut that opens in the browser instead. [Reach IBRAMENU away from home](away-from-home.md)
shows two ways to get a trusted certificate, and [your own certificate](https.md#use-your-own-certificate)
is a third.

The app is the same page as in the browser. It needs a connection to your IBRAMENU and shows
nothing without one, because a page about your servers should never show old data as if it were
current. The phone must be on your network, or reach it as described in
[Reach IBRAMENU away from home](away-from-home.md).

## Search everything

Press **Ctrl+K** (**⌘K** on a Mac) or **/** on any page, or the magnifying glass in the bar at
the top, which is how to open it on a phone. One box finds every virtual machine, container, Linux
server, Docker container, app and page by name, and also by where it is or how it is: "pve2",
"stopped" or "media sonarr" work too. Move with the arrow keys, open with Enter, close with Esc.

- A **guest** or a **server** opens on its page, marked. A **Docker container** opens its server's
  list of containers with that container found. An **app** opens the Apps page with it found.
- **Actions** start what you would otherwise click to: "Create a VM or container", "Install an
  app", "Add a Linux server", "Pending updates on media", "Snapshots of plex", "Open Sonarr" (the
  app's own web interface, in a new tab).
- **Nothing changes a server straight from the search.** "Reboot media" or "Shut down plex" opens
  the same question the page asks, and nothing happens until you answer it.
- You find what your [role](people.md) lets you see. A viewer is offered no reboot or shut down,
  and only an administrator is offered Create or the forms that add servers.

Before you type, the search lists the common actions and every page, so it works as a menu too.
It reads your servers when it opens and keeps that for half a minute. If a server didn't answer,
it says which one, so you know what may be missing.

## Lists remember how you left them

The search words, the filter buttons and the sorting of a list stay as you left them while you
look at other pages, and after a reload. They are kept in the browser's tab, not on the server:
they are gone when you close the tab or sign out, and other people don't see them. A link or a
search result that leads to one guest shows it whatever was filtered before.

Press a **column heading** to sort a table by it: once for lowest first, again for highest first,
and a third time for the usual order. An arrow beside the heading shows the direction. This works
for Proxmox guests, the Linux servers on the home page, Docker containers, images, networks and
volumes, pending updates and services. On a phone, where a table is shown as cards, "Sort by" is
beside the search box of the guests, containers and pending updates.

## Light or dark

IBRAMENU follows your device: dark when it is set to dark, light when it is set to light. To
choose yourself, press the round button with the sun, moon or screen in the bar at the top (it
is also in the corner of the sign-in page) and pick **Light**, **Dark** or **Match my device**.

Each browser remembers its own choice, so your phone can be dark while your PC stays light. The
choice stays in that browser and is not part of your account: a new browser, or one whose site
data was cleared, follows the device again.

## The home page

After you sign in, IBRAMENU opens on **Home**. It shows everything at a glance, and changes nothing:

- **The numbers at the top:** how many servers need attention, how many are online, pending
  updates and how many of them are security updates, guests that no backup job covers, and failed
  backups. Pending updates count your Linux servers and the Proxmox nodes together.
- **Needs attention:** one line for each problem, with the server it is about. A full disk, a
  server that needs a reboot, a failed service, an unhealthy container, an offline node, storage
  that is full, a guest without a backup job and a backup that failed are all listed here.
- **Last 24 hours:** what ran by itself, so that one look in the morning says how the night
  went. One line for each scheduled check, patch window and workflow that ran, is still running,
  or was missed, with how it ended and a link to its report, and one for the
  [scheduled backup of IBRAMENU itself](backup.md#scheduled-backups). A backup that failed
  stays there until the next one works. The section is missing when nothing ran. At most six
  schedules are listed; the Maintenance page has them all.
- **Proxmox and backups:** one line for each Proxmox server, with its nodes, guests,
  [pending updates of Proxmox itself](proxmox.md#pending-updates-of-proxmox-itself), backup jobs,
  the next backup and the last backup that worked. A failed backup stays listed until a later
  backup of the same guest works, or Proxmox drops it from its list of recent tasks.
- **Linux servers:** one line for each server, with the ones that need attention first. Show only
  those, or find a server by name.

The page reads everything again every minute while it is open, and "Refresh" does it now. It only
asks a Linux server what that server allows: with "services" or "docker" off, those columns show a
dash.
