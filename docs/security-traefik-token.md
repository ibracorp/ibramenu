# Cloudflare token shared with other apps (fixed in 2.5)

## Who is affected

You are affected if you installed Traefik from IBRAMENU 2.4 or earlier, and also installed other
apps from the menu. IBRAMENU gave those apps your Cloudflare API token, domain and email address
as environment variables. Any of those apps, or anyone who can inspect their containers, could
read the token.

Updating IBRAMENU protects apps you install from now on. It does not change apps that are already
installed, so follow the steps below as well.

## 1. Find affected apps

```bash
sudo grep -l '/opt/appdata/.traefik.env' /opt/appdata/*/compose.yaml
```

If this prints nothing, no installed app is affected and you can stop here. Traefik itself may be
listed. That is expected, and the next step is safe for it because it has its own copy of the token.

## 2. Remove the token from them

This saves each original file as `compose.yaml.pre-2.5`, removes the one line that shares the token,
and recreates the container. App data is not touched. Running apps restart briefly, and stopped
apps stay stopped.

```bash
sudo bash <<'SCRIPT'
for file in $(grep -l '/opt/appdata/.traefik.env' /opt/appdata/*/compose.yaml); do
  cd "$(dirname "$file")" || continue
  echo "Fixing $file"
  running=$(docker compose ps -q --status running)
  sed -i.pre-2.5 '\|^ *- /opt/appdata/\.traefik\.env *$|d' compose.yaml
  if [ -n "$running" ]; then
    docker compose up -d
  else
    docker compose up --no-start
  fi
done
SCRIPT
```

Run the command from step 1 again. It should now print nothing.

If you edited an app yourself to use `DOMAIN` or `EMAIL` from Traefik's settings, add those values
to that app's own `.env` file.

## 3. Replace the token

Treat the old token as exposed, even if you trust the apps.

1. In the Cloudflare dashboard, open **My Profile > API Tokens** open the menu beside the token, and
   choose **Roll**. This cancels the old value and keeps the same permissions.
2. Put the new value in `/opt/appdata/.traefik.env` and in `/opt/appdata/Traefik/compose.yaml`,
   replacing the old `CF_DNS_API_TOKEN` value in both.
3. Restart Traefik: `cd /opt/appdata/Traefik && sudo docker compose up -d`
4. If SWAG or anything else uses the same token, update it there too. SWAG keeps it in
   `/opt/appdata/Swag/dns-conf/cloudflare.ini`.

If the token can do more than read zones and edit DNS for the domains Traefik manages, create a
narrower one instead of rolling it.
