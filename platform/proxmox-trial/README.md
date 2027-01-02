# A real Proxmox VE in the checks: a trial

Every fault that a real Proxmox node showed so far was something the project's stand-in for
Proxmox did not know. This folder tries the way out: install a real Proxmox VE in a virtual
machine on one of GitHub's test machines, and let IBRAMENU work against it.

`run.sh` downloads Proxmox's installer, prepares it with Proxmox's own tool for
[unattended installs](https://pve.proxmox.com/wiki/Automated_Installation), installs and starts
Proxmox VE in QEMU, and then:

1. runs IBRAMENU's own setup command in the node's shell, and connects with the code it prints,
2. reads the inventory,
3. downloads a Debian template on the node and creates a container from it,
4. has IBRAMENU start the container, take a snapshot, back it up and shut it down, and compares
   each result with what Proxmox itself says.

It prints how long each step took. The workflow **Proxmox trial** runs it when a pull request
changes this folder, and is not one of the checks that a merge waits for.

What it is not, yet: it does not create guests through IBRAMENU's Create page, restore, resize,
try Proxmox VE 8 or a cluster, or run `packaging/proxmox-install.sh`. Those are the next steps
if the trial shows that a run fits into GitHub's machines. Until then nothing in
[What is proven](../docs/proven.md) may name this as a check.
