# Code Server installed without a password (fixed in 2.5)

## Who is affected

You are affected if you installed Code Server from IBRAMENU 2.4 or earlier and did not add a
password yourself. Anyone who could reach port 8443 could open the editor and its terminal without
signing in. It runs as root in its container and can change everything in `/opt`, including the
IBRAMENU scripts that you run as root. That can lead to full control of the server.

Updating IBRAMENU does not change a Code Server that is already installed. Follow the steps below.

## 1. Check for a password

```bash
sudo grep -c 'PASSWORD=' /opt/appdata/code-server/compose.yaml
```

`0` means that no password is set in the IBRAMENU configuration.

## 2. Stop it, then install it again

```bash
sudo docker stop code-server
```

Update IBRAMENU, then install Code Server again from the menu. Your settings and files are kept, but
changes you made to `compose.yaml` are replaced, so copy that file first if you edited it. The new
password is shown at the end. To see it again:

```bash
sudo grep 'PASSWORD=' /opt/appdata/code-server/compose.yaml
```

## 3. Decide whether the server can still be trusted

If port 8443 was reachable from the internet, or by people or devices you do not trust, assume that
someone may have used it:

- Replace passwords, tokens and keys stored under `/opt`, including those in `/opt/appdata`.
- Look for files you do not recognise, starting with recent changes:
  `sudo find /opt -type f -mtime -30 -name '*.sh'`
- If anything looks wrong, rebuild the server from a backup made before Code Server was installed.

## Keep it private

The connection is not encrypted, so the password can be read by others on the same network. Use Code
Server through a VPN or a reverse proxy with HTTPS, and do not open port 8443 to the internet.
