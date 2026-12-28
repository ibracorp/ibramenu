# Docker API open to the network through Dockerproxy (fixed in 2.5)

## Who is affected

You are affected if you installed Dockerproxy from IBRAMENU 2.4 or earlier. It opened port 2375 on
every network interface, with no login. Anyone who could reach that port could read the settings
and logs of every container on the server, including passwords stored in environment variables.
They could not start, stop or change containers.

Docker opens ports ahead of `ufw` rules, so a `ufw` rule may not have blocked it.

Updating IBRAMENU does not change a Dockerproxy that is already installed. Follow the steps below.

## 1. Check whether the port is open

```bash
sudo docker port Dockerproxy
```

If this prints nothing, you are not affected. A line with `0.0.0.0:2375` or `[::]:2375` means the
port is open.

## 2. Close it

Dockerproxy stores no data, so the simplest fix is to update IBRAMENU and install Dockerproxy again
from the menu.

If you customised its settings, keep them and limit the port to the server itself instead:

```bash
cd /opt/appdata/Dockerproxy
sudo sed -i.pre-2.5 's/^PORTE=2375$/PORTE=127.0.0.1:2375/' .env
sudo docker compose up -d
```

Run the check from step 1 again. It should print nothing, or only `127.0.0.1:2375`.

Traefik and other apps on the same Docker network keep working through `tcp://Dockerproxy:2375`.
Anything on another machine that used the port stops working. Do not open the port again for it. Use
[SSH or TLS](https://docs.docker.com/engine/security/protect-access/) instead.

## 3. Replace exposed passwords

If the server is reachable from the internet, or by people or devices you do not trust, replace any
passwords, tokens and keys that your containers receive as environment variables.
