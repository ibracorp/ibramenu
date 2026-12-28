# IBRAMENU 2.5

A security and reliability release for the Bash menu. It adds no new apps.

## Update

Run `ibraupdate`. When it asks for the Docker network, type `ibranet`, or your own network name if you
changed it. If you leave it blank, version 2.5 uses `ibranet`.

Updating does not restart or change apps you already installed. Some of them need a step from you.

## What you need to do

Only look at the apps you installed with version 2.4 or earlier. Start at the top.

| You installed | Do this |
|---|---|
| Code Server | [Give it a password](security-code-server-password.md). It ran without one, with full access to the server |
| Dockerproxy | [Close its port](security-dockerproxy-port.md). It showed container settings and logs to your network |
| Traefik, and any other app | [Stop sharing your Cloudflare token](security-traefik-token.md) with those apps |
| Traefik | [Repair it](fix-traefik-start.md) if it stops after a restart |
| Linkwarden | Install it again from the menu. It could not reach its database |
| Traefik, SWAG, Vaultwarden, Authentik, Linkwarden or Komf | [Close their saved passwords](security-saved-secrets.md) if other people can log in to the server |
| Most other apps | [Turn AppArmor protection back on](security-apparmor.md) when it suits you. Skip this for Docker inside an LXC |

## Security

- Apps no longer receive the Cloudflare token, domain and email address saved for Traefik.
- Dockerproxy is only reachable by other containers.
- Code Server always has a password.
- Apps keep Docker's AppArmor protection, except inside an LXC, where it often stops them from starting.
- Saved passwords and tokens can only be read by root. `docker compose` commands in the folders of
  those apps now need `sudo`.

## Fixes

- Traefik starts with its settings and works with the current version.
- Docker installs correctly on Debian and on systems based on Debian or Ubuntu.
- Linkwarden reaches its database, and creates its own passwords.
- A blank network name during an update no longer breaks installing apps.
- Menus with 10 or more entries accept every choice.
- Links to pages that no longer exist are replaced.
- The Supporter Menu no longer sells anything. Existing tokens keep working.

## Known limits

- Installing Traefik again replaces changes you made to its settings files.
- Installing Authentik again creates a new database password, which does not match an existing database.
- Most apps are not started in our automatic tests.
