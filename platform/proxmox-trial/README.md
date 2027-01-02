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

**First result, 2 January 2027:** it fits. On GitHub's standard machine (4 processors, 16 GB)
the whole run took 6 minutes 38 seconds with Proxmox VE 9.3.1, and all 19 steps passed at the
first try: about 2 minutes to download and prepare the installer, 2.5 minutes to install, under
half a minute to start, and 2 minutes for IBRAMENU's part.

The next two runs failed, and both times the trial was wrong, not IBRAMENU. First the
container asked QEMU's network for an address and was given the node's own, so the node could
not be reached any more: it has a fixed address now. Then the trial asked IBRAMENU for the
container's state in the same second as the start ended, before Proxmox had refreshed its own
list: it waits up to half a minute now. One pass is not yet a check that people can lean on.

What it is not, yet: it does not create guests through IBRAMENU's Create page, restore, resize,
try Proxmox VE 8 or a cluster, or run `packaging/proxmox-install.sh`. Those are the next steps,
together with making it a check that runs every night and before a release. Until it is one,
nothing in [What is proven](../docs/proven.md) names it as a check.
