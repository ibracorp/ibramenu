# Create a container or a virtual machine

The Create page makes a new guest on a connected Proxmox server, one step at a time.

Creating needs more rights in Proxmox than starting and stopping, so it has a third token of its
own. It is optional: leave it out, and everything else works as before. Press "Turn on creating"
and enter the token. The setup command above does this for you. By hand, these commands, run on the Proxmox server as root, make one:

```bash
pveum role add IbramenuCreate --privs "VM.Allocate VM.Clone VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options VM.Config.Cloudinit VM.PowerMgmt VM.Backup VM.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use"
pveum user add ibramenu-create@pve
pveum acl modify /vms --users ibramenu-create@pve --roles IbramenuCreate
pveum acl modify /storage --users ibramenu-create@pve --roles IbramenuCreate
pveum acl modify /sdn/zones --users ibramenu-create@pve --roles IbramenuCreate
pveum user token add ibramenu-create@pve create --privsep 0
```

Know what you hand over: Proxmox has one right, `VM.Allocate`, for both creating and deleting a
guest, so a token that can create can also delete on the paths you give it. IBRAMENU itself only
deletes a guest that one of its own runs created, and only when you ask and confirm with your
password. To limit the token, give the role on narrower paths, such as `/storage/local-lvm` for
one storage and `/sdn/zones/localnetwork/vmbr0` for one network. If a right is missing, the step
that needs it fails and names the right and the path.

`VM.Backup` is there for restoring: Proxmox only lets a token read a guest's backup with that
right on the guest and `Datastore.AllocateSpace` on the storage that holds the backup. In Proxmox
the same two rights also allow making and deleting backups of that guest. IBRAMENU never deletes a
backup. If you made the role for an earlier version, restoring is refused until you add the right.
Either run the setup command again from "Change permissions", or add it by hand:

```bash
pveum role modify IbramenuCreate --append 1 --privs VM.Backup
```

If you limited the token to certain storage, it also needs the storage that holds your backups.

- A **container** is made from a container template on the node. "Download a template" under the
  Template field gets one from Proxmox's own list: see [Download a container template](#download-a-container-template).
  It is never a privileged container. Give it your public SSH key to sign in
  as root. Without a key and without a console password, the only way in is `pct enter ID` in the
  node's shell.
- A **virtual machine** is a full copy of a template that has a Cloud-Init drive, which is how
  Proxmox gives the copy its name, address, sign-in name and SSH key. IBRAMENU does not make the
  template. The form shows these commands with your storage and network filled in, under "How do
  I make a template?". One way to make one from a Debian cloud image, on the Proxmox node:

  ```bash
  wget https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2
  qm create 9000 --name debian-13-template --memory 2048 --cores 2 --net0 virtio,bridge=vmbr0 --scsihw virtio-scsi-single
  qm set 9000 --scsi0 local-lvm:0,import-from=$PWD/debian-13-genericcloud-amd64.qcow2
  qm set 9000 --ide2 local-lvm:cloudinit --boot order=scsi0 --serial0 socket --vga serial0
  qm template 9000
  ```

  The copy keeps what the template's network card carries: Proxmox's firewall switch, a VLAN
  tag, the MTU. Only the network (the bridge) is the one you choose. The form says so under the
  template when it has the firewall on or a VLAN tag.
- **QEMU guest agent** is a tick box for virtual machines, on unless you turn it off. With the
  agent, Proxmox shows the machine's addresses, shuts it down cleanly and pauses its disks for a
  moment while a backup is taken. IBRAMENU turns the setting on in Proxmox. The agent itself is
  a package inside the machine, `qemu-guest-agent`: when IBRAMENU
  [sets the server up](#set-up-the-new-server), it installs it there. With "Just create it",
  install the package yourself or use a template that brings it. Until the agent runs, Proxmox
  shows no addresses and waits a moment for it before each shutdown and backup. That is also why
  a machine with an address from DHCP is still asked for once during setup, unless its template
  already brings the agent. Unticked, the setting is turned off, also when the template had it on.
- **A console password** is optional. It is a way in through the console in Proxmox when the
  network or your key does not work: for the name you chose on a virtual machine, for root on a
  container. IBRAMENU passes it to Proxmox once, keeps it encrypted only until then, and never
  shows or logs it. Use one that you use nowhere else, keep SSH on keys only, and change it with
  `passwd` if it was ever shared. Debian and Ubuntu do not let root sign in over SSH with a
  password, so on those templates it works on the console only; check other templates yourself.
- **The public SSH key** is the key of the computer you will sign in from: your own computer, or
  the Proxmox server if you work in its shell. Show it with `cat ~/.ssh/id_*.pub` (on Windows:
  `type $env:USERPROFILE\.ssh\id_*.pub`), which finds the key whichever kind it is: a Proxmox
  server usually has `id_rsa.pub` and no `id_ed25519.pub`. If there is none, `ssh-keygen -t ed25519`
  makes one. Paste one whole line. Unless you set a console password, the console in Proxmox does
  not let you sign in to a new virtual machine; use `ssh name@address` from that
  computer. The form explains this under "Where do I get this key?".
- You review everything before anything is sent. Then each step is shown as it happens: create or
  copy, set size and network, grow the disk, start.
- **Stop** beside a run that is under way ends it at the step it is on, after a question. If
  Proxmox is working on that step, IBRAMENU asks it to stop its task, and Proxmox clears away
  what the task had begun, such as a half-made copy. Steps that were finished stay. The run then
  offers the same three ways on as after a failed step, with "Go on from the stopped step" in
  place of a retry. A run that is removing a guest can't be stopped.
- **If a step fails, the run stops there.** The steps before it stay done, and nothing is removed.
  You can try the failed step again (it first looks at what is there, so nothing is made twice),
  keep the guest and finish it in Proxmox, or have IBRAMENU remove it. Removing asks for the name
  of the guest and your password, and only ever deletes the guest that this run created: the run
  writes a mark into the notes of its guest and checks for it first. A guest that someone else
  made with the same ID is left alone.
- A restart of IBRAMENU in the middle loses nothing: a step that Proxmox had accepted is followed
  again.

Use a virtual machine for Docker. Docker inside a container is possible, but an update of
Proxmox or of Docker can break it.

## Set up the new server

Under "After it's created" the form offers to go on once the guest runs, so that you end with a
server you can manage here. It is a choice: "Just create it" leaves the guest untouched.

- IBRAMENU makes a key pair for this run alone and gives the public half to the new guest together
  with your own key. It signs in once over SSH (port 22) from the machine IBRAMENU runs on, as root
  in a container and as your sign-in name with `sudo` in a virtual machine. It runs three fixed
  scripts and nothing else: install the agent, install Docker if you asked for it, remove the key.
  There is no way to type a command of your own.
- The agent is installed with the limit you chose, "read-only" or "manage", exactly as the command
  on the Linux servers page would. The address you enter is how the new server reaches IBRAMENU.
- Setting up needs a Debian or Ubuntu template. For a container from another template, such as
  Alpine, the form says so under "Set it up": choose "Just create it" or another template.
- Docker with Compose comes from Docker's own package source, on Debian and Ubuntu.
- At the end the key's line is removed from the server and the private half is destroyed, also
  when a step failed and you choose "Keep it as is". The run shows the fingerprint of the key
  that the new server presented, and stops if another machine answers at that address later.
- A container may get its address from your network (DHCP): Proxmox tells IBRAMENU which one. For
  a virtual machine with DHCP, Proxmox only knows the address when the template has the QEMU guest
  agent installed and turned on. Without it, the run pauses after the start and asks you for the
  address, which your router lists and the machine prints on its console while it starts. A wrong
  address can be corrected after the agent step fails. A fixed address avoids the question.
- **Docker in a container** needs the setting `keyctl`, which Proxmox lets only root on the node
  change, not a token. The run pauses before the container starts and shows the one command to run
  in the node's shell (`pct set ID --features nesting=1,keyctl=1`), then goes on when you say so.
- The last step looks whether a backup job in Proxmox covers the new guest, and says so if none
  does. It only reads. IBRAMENU does not change your backup jobs.

## Download a container template

A new container needs a template, such as Debian 13 or Ubuntu 24.04. On the Create form, choose
"Container (LXC)", press "Download a template" under the Template field, pick one and press
Download. Proxmox downloads the file from its own list and checks it, exactly as its own
"Templates" button does. When it has finished, the template is selected in the form. The download
also shows under "Latest actions" on the Proxmox page and on the Activity page.

The list has the plain operating systems first, then the TurnKey Linux images that come with an
application. A node downloads one template at a time.

Downloading needs one more privilege in Proxmox, `Datastore.AllocateTemplate`, which is optional
and not part of the role unless you ask for it. Know what you hand over: with it, the create token
can add and remove container templates and ISO images on the storage you gave it, and nothing else
new. Until the token has it, the form shows this command to run in the shell of a Proxmox node, as
root:

```bash
pveum role modify IbramenuCreate --append 1 --privs Datastore.AllocateTemplate
```

The setup command sets the role to exactly what you tick, so tick "Download container templates"
under "Create guests" when you run it again, or the privilege is taken away. Without the
privilege, download templates in Proxmox as before: open a storage, CT Templates, Templates.

## Install apps on the new server

With **Install Docker, ready for apps** ticked, the form shows **Apps to install**. Pick a
bundle, such as "Media server", or open **All apps** and tick single ones. The review lists them
before anything is created. This is the quick way from nothing to a working server: one form,
one run.

- The apps are installed after Docker and after the temporary key is gone, through the new
  server's agent, exactly as [Install several apps](apps.md#install-several-apps-at-once) on the
  Apps page does: one after the other, with default settings.
- **If one app fails, the others still go ahead and the run still finishes.** The step "Install
  the apps" then says "Needs attention" and lists each app as installed or not installed, with
  the reason. The server itself is ready. Install the missing apps from the Apps page.
- Apps that need special access, such as Portainer or Plex, and apps that need a setting from you
  can't be chosen here, because a new server allows no special access yet. Add them from the Apps
  page afterwards.
- The form adds up the memory the apps recommend. Give the server at least that much.
- The review says [who can reach the apps](apps.md#who-can-reach-an-app), going by the static
  address you typed, and names the ones that have no sign-in or let the first visitor become
  the administrator. With an address from DHCP it can't know yet and says so. If the server gets
  an address on the internet, its apps are open to everyone as soon as they start.
- Open each new app straight away and set up its first account. The step "Install the apps"
  says under each installed app what to do first.

Not yet tried on a real Proxmox server: so far it has run against the tests' stand-in for Proxmox.
