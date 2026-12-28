# Apps installed without AppArmor protection (fixed in 2.5)

AppArmor limits what a container can do to the server if an app is broken into. IBRAMENU 2.4 and
earlier switched it off for almost every app. From 2.5, apps keep Docker's default protection.

Turning it off did not by itself let anyone in, so this is less urgent than the other 2.5 notices.

## Docker inside an LXC

Docker inside an LXC often cannot load AppArmor protection, and then fails to start apps. IBRAMENU
detects an LXC and keeps AppArmor off there, as before. If you need stronger separation, run Docker
in a VM.

## Apps you installed earlier

Updating IBRAMENU does not change them. On a normal server or VM, this turns protection on for one
app. Do not do this inside an LXC. Replace `sonarr` with the app's folder name:

```bash
cd /opt/appdata/sonarr
sudo sed -i.pre-2.5 '/^    security_opt:$/{N;/apparmor:unconfined$/d}' compose.yaml
sudo docker compose up -d
```

If the app stops working, put the old file back:

```bash
sudo mv compose.yaml.pre-2.5 compose.yaml
sudo docker compose up -d
```

## Choosing for yourself

If an app needs AppArmor off, or detection gets it wrong, start the menu like this. The setting
applies to apps you install during that session. Use `on` to force protection on.

```bash
sudo IBRAMENU_APPARMOR=off /opt/ibracorp/ibramenu/ibramenu.sh
```
