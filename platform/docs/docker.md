# Docker on a Linux server

**Docker** on a server shows what its Docker service runs: Compose projects with their containers,
then the containers without a project. Each container has its state and health, **Details** (why
it stopped, restarts, failing health checks, ports, networks and storage) and **Log** (the latest
200 lines). **Images**, **Networks** and **Volumes** list what the server keeps and which
containers use it. This works with `"docker": "read-only"`, the setting of the command as shown.
It is the same for Docker in a virtual machine, on a physical server and inside a Proxmox
container (LXC): install the agent where Docker runs.

How IBRAMENU reaches Docker:

- The agent's root half asks the Docker service on the server's own socket,
  `/var/run/docker.sock`. The socket is not opened to the network, not mounted into a container,
  and not handed to IBRAMENU. IBRAMENU can only ask the agent for a fixed list of things, and the
  half of the agent that talks to the network cannot open the socket at all.
- A container's environment and command are never read, because passwords are commonly kept
  there. A log can still hold what a container printed by mistake. If that worries you for a
  server, set its `docker` to `off`.
- Details warn about a container that runs privileged or can reach the Docker socket itself.

**Check for image updates** makes the server ask each registry whether it has other content under
the name of an image that a container uses, such as `nginx:1.27`. Nothing is downloaded or
changed. It runs only when you press it, and the questions count towards a registry's limit for
anonymous use. An image from a private registry, one that was built on the server, and one that is
pinned to exact content show as "Unknown".

With `"docker": "manage"` in the server's policy file you can also:

- **Start**, **Stop** and **Restart** a container, or every container of a Compose project. A
  project is started oldest container first and stopped newest first, which is the order Compose
  made them in.
- **Update** the images of a Compose project after a check found newer ones. You approve the
  exact content that the check found. The server asks the registries again, and changes nothing
  if one has something else by then. Otherwise it runs `docker compose pull` and `docker compose
  up --detach` for the services that use those images, with the project's own folder and files.
  Volumes and folders are kept. If the Compose file changed since the containers were made, those
  changes take effect too. This needs the Compose plugin on the server and the Compose file where
  it was. A container without a Compose project is not updated from here. Twenty seconds after
  the containers were made again, the server looks at them: if one keeps restarting, has stopped
  with an error or fails its health check, the update is shown as failed and names it. Nothing
  is rolled back.

Nothing is deleted from here: no container, image, volume or network. Every change is asked
before it is done, listed under "Latest changes" and written to the audit log. Docker without
root rights and Podman use another socket and are not supported yet.

## Remove unused images

Every update of an image leaves the old one on the server, and over months they fill its disk.
**Images** says how many images no container uses and how much room they take. With
`"docker": "manage"`, **Remove unused images** lists exactly which ones would go and asks
before anything happens.

- An image is unused when no container was made from it, whether that container runs or is
  stopped, and when no restore point of an app goes back to it.
- Only images are removed. No container, no volume and no folder is touched.
- The server looks again at the moment it removes them. An image that something started to use
  meanwhile stays, and the result names each image that was removed or kept, and why.
- An image that is needed later is downloaded again. One that you built on the server yourself
  can't be downloaded, so check the list for those.
- The room that is freed can be less than the list adds up to, because images share parts and
  a shared part stays while another image needs it.
