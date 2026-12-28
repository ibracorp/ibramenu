# Saved passwords and tokens readable by other users (fixed in 2.5)

## Who is affected

IBRAMENU 2.4 and earlier saved some passwords and tokens in files that every user account on the
server could read. This matters if other people can log in to your server, or if a program running
under another account is not trustworthy. If you are the only user, it is less urgent.

| Installed from the menu | What could be read |
|---|---|
| Traefik, SWAG | Cloudflare API token |
| Vaultwarden | Admin page token |
| Authentik | Database password and secret key |
| Linkwarden | Database password and secret |
| Komf | Komga login |
| Media SMB mount | Not affected on most systems, because `/root` is private |
| Supporter Menu | Supporter token |

Updating IBRAMENU protects new installs. It also closes the Supporter token file the next time you
open the menu. Apps that are already installed need the step below.

## 1. Close the files

This changes only who can read the files. Apps keep running.

```bash
sudo bash <<'SCRIPT'
cd /opt/appdata || exit 1
for file in .traefik.env Traefik/.env Traefik/compose.yaml* Swag/dns-conf/cloudflare.ini \
  vaultwarden/.env vaultwarden/compose.yaml* authentik/.env* Linkwarden/.env Komf/.env \
  /opt/ibracorp/token /opt/ibracorp/ibramenu-supporter/.git/config /root/.storage_credentials; do
  if [ -f "$file" ]; then
    chmod 600 "$file" && echo "Closed $file"
  fi
done
SCRIPT
```

From now on, use `sudo` for `docker compose` commands in those folders. Apps installed before 2.5
may also refer to `.traefik.env`, so use `sudo` for them too, or follow the
[Cloudflare token guide](security-traefik-token.md) to remove it from them.

## 2. Replace what others may have seen

If people you do not fully trust can log in to the server, replace the Cloudflare token as described
in [step 3 of the Cloudflare token guide](security-traefik-token.md#3-replace-the-token), and change
the other passwords inside each app.
