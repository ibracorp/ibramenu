# Traefik does not start, or ignores its settings (fixed in 2.5)

## Who is affected

You are affected if you installed Traefik from IBRAMENU 2.4 or earlier and it now runs Traefik 3.

The installer wrote a setting that Traefik 3 no longer accepts. It also started Traefik before
writing the settings. Traefik therefore looked fine right after installing, but was not using your
domain or HTTPS. At the next restart it read the settings and stopped.

Updating IBRAMENU does not change a Traefik that is already installed. Follow the steps below.

## 1. Check

```bash
sudo grep swarmModeRefreshSeconds /opt/appdata/Traefik/traefik.yml
sudo docker exec Traefik traefik version
```

You are affected if the first command prints a line and the version starts with 3. If the second
command says that the container is restarting, you are affected too.

## 2. Fix it

This removes the one setting, keeps a copy of the file, and restarts Traefik. Your other settings
and certificates stay as they are.

```bash
cd /opt/appdata/Traefik
sudo sed -i.pre-2.5 '/^ *swarmModeRefreshSeconds:/d' traefik.yml
sudo docker restart Traefik
```

Do not reinstall Traefik from the menu if you have changed `traefik.yml` or `fileConfig.yml`.
Installing again replaces both files.

## 3. Check again

```bash
sudo docker ps --filter name=Traefik
```

After a minute the status should say `Up`, not `Restarting`. If it still restarts,
`sudo docker logs --tail 20 Traefik` shows the reason.

New installs use Traefik's own test certificates until you change `caServer` in `traefik.yml`, so a
browser warning about the certificate is expected at first.
