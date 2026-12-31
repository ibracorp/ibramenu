# Who can open it, and HTTPS

## Who can open it

After installing, every computer on your network can open IBRAMENU on port 8090, like most apps of
this kind. The connection is encrypted with HTTPS, which IBRAMENU sets up by itself (see
[HTTPS](#https) below). Still, keep it on a network you trust or behind a VPN, and never open the
port to the internet. [Reach IBRAMENU away from home](away-from-home.md) shows how to open it from
somewhere else.

To let only this machine connect, for example because a reverse proxy on it is the way in:

- With Docker, add `IBRAMENU_BIND=127.0.0.1` to a file named `.env` beside `compose.yaml` if the
  proxy runs on the same machine, or remove the `ports` lines if it shares a Docker network with
  IBRAMENU. Then run `docker compose up -d`. `IBRAMENU_PORT` changes the port.
- Without Docker, run `sudo systemctl edit ibramenu`, add the two lines below, and restart the
  service.

  ```
  [Service]
  Environment=IBRAMENU_LISTEN=127.0.0.1:8090
  ```

With the port closed like this, you can still reach it without a proxy through a tunnel from your
own computer: `ssh -L 8090:127.0.0.1:8090 <user>@<address of the machine>`, then open
<http://127.0.0.1:8090>. A connection from the machine itself needs no HTTPS, so there is no
warning.

## HTTPS

IBRAMENU encrypts the web interface by itself. Nothing needs to be set up, and the address and
port stay the same: port 8090 answers both `https://` and `http://`, and a browser that comes
over `http://` is sent on to `https://`.

**The first time, your browser shows a warning** such as "Your connection is not private". That
is expected. On its first start IBRAMENU makes its own certificate, and no browser knows it yet.
Choose **Advanced**, then **Proceed** (Chrome, Edge), **Accept the Risk and Continue** (Firefox)
or **visit this website** (Safari). The browser remembers your choice. IBRAMENU shows a page that
explains this before the warning comes.

To be sure that the warning is about your IBRAMENU and nobody in between, compare fingerprints.
Click the warning's certificate details in the browser, and look for the SHA-256 fingerprint. On
the machine that runs IBRAMENU, show the real one:

```bash
docker compose exec ibramenu /ibramenu certificate      # with Docker
sudo -u ibramenu IBRAMENU_DATA_DIR=/var/lib/ibramenu ibramenu certificate   # without Docker
```

The same fingerprint is in the log at every start. If both match, the connection is yours. If the
browser ever warns again without a reason, compare again before you continue. One reason is
normal: the certificate is valid for a little over two years, and IBRAMENU replaces it a month
before it ends.

The certificate and its key are in the folder `https` of the data folder. Delete the folder and
restart to get a new one.

### Use your own certificate

With a certificate that your devices already trust, there is no warning at all. Any certificate
in PEM form works: from Let's Encrypt, from your VPN's certificate command, from your own
certificate authority or from `mkcert`. Point IBRAMENU at the certificate (with its chain) and
its key, and open IBRAMENU by a name that the certificate is for:

- With Docker, put this in a file named `compose.override.yaml` beside `compose.yaml`, then run
  `docker compose up -d`. User `65532` must be able to read both files.

  ```yaml
  services:
    ibramenu:
      volumes:
        - /folder/with/your/certificate:/certificates:ro
      environment:
        IBRAMENU_HTTPS_CERT: /certificates/fullchain.pem
        IBRAMENU_HTTPS_KEY: /certificates/privkey.pem
  ```

- Without Docker, run `sudo systemctl edit ibramenu`, add the lines below, and restart the
  service. The user `ibramenu` must be able to read both files.

  ```
  [Service]
  Environment=IBRAMENU_HTTPS_CERT=/etc/ibramenu/fullchain.pem
  Environment=IBRAMENU_HTTPS_KEY=/etc/ibramenu/privkey.pem
  ```

When the files change, for example after a renewal, IBRAMENU uses the new ones within a minute,
without a restart. If the new files can't be read, it keeps the previous certificate and says so
in its log.

#### Make browsers always use HTTPS

With your own certificate, you can add the setting `IBRAMENU_HTTPS_ALWAYS=on`, next to the two
above. IBRAMENU then tells every browser that opens it to use HTTPS for its name from then on
(this is called HSTS). After that, typing the address without `https://` never sends anything
unencrypted, even on a network where someone is trying to get in between.

It is off by default, because a browser applies it more widely than you might expect:

- It counts for the **name**, on **every port**. If other apps on the same name are opened over
  plain HTTP, such as `http://server.example.net:8989`, browsers that have opened IBRAMENU will
  insist on HTTPS for them too, and they stop opening. Turn it on only if IBRAMENU has a name of
  its own, or everything on that name uses HTTPS.
- Each browser remembers it for 30 days after its last visit. Turning the setting off, or turning
  HTTPS off, doesn't make browsers forget sooner.
- It has no effect when IBRAMENU is opened by an IP address, and IBRAMENU refuses to start with
  it when it uses the certificate it made itself: browsers ignore it for a certificate they warn
  about.

Behind your own reverse proxy with HTTPS, set this in the proxy instead.

If you'd rather tell your devices to trust the certificate that IBRAMENU made, add the names and
addresses that you open IBRAMENU by to the setting `IBRAMENU_HTTPS_NAMES`, such as
`ibramenu.lan,192.168.1.20`, restart, and import `https/certificate.pem` from the data folder
into the device. It is a certificate for this one server and can't vouch for any other site.
Not every phone accepts a certificate like that; your own certificate is the surer way.

### Behind a reverse proxy

A reverse proxy such as Caddy, Traefik, Nginx Proxy Manager or SWAG that passes requests on to
`http://…:8090` **keeps working as it is**. IBRAMENU recognises a proxy by the headers that
proxies add (`X-Forwarded-For`, `X-Forwarded-Proto` and the like), or by its address when
`IBRAMENU_TRUSTED_PROXIES` names it, and answers it over plain HTTP as before. Your proxy's own
HTTPS protects the way to the browser. You can also point the proxy at `https://…:8090`; it then
has to accept IBRAMENU's own certificate.

If the proxy adds no such header (a bare `proxy_pass` in Nginx, for example), browsers get sent
to an address that does not exist. Then name the proxy in `IBRAMENU_TRUSTED_PROXIES`, or add
`proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` to it.

Tell IBRAMENU which address the proxy calls from in any case, with the setting
`IBRAMENU_TRUSTED_PROXIES`: `127.0.0.1` for a proxy on the same machine, or the network that the
proxy's container is on, such as `172.18.0.0/16`. With Docker it goes in the `.env` file, and
without Docker in another `Environment=` line. IBRAMENU then counts each person's wrong sign-in
attempts for their own address, as the proxy reports it in the `X-Forwarded-For` header, and its
log names that address. Without the setting, everyone behind the proxy counts as the proxy, so
anyone who can reach it can make you wait to sign in by guessing wrong. Name only your own proxy:
whoever can call IBRAMENU from a named address can claim to be any address.

When a page reaches the browser without encryption anyway, a bar at the top says so.

### Turn it off

Set `IBRAMENU_HTTPS=off` (with Docker in the `.env` file, and you need the current
`compose.yaml`; without Docker in an `Environment=` line) and restart. Port 8090 then answers
plain HTTP only, as it did before 3.0.0-preview.2, and your password crosses the network
unencrypted unless something else protects it.

The port for agents, 8443, is separate. It has always encrypted by itself, and nothing here
changes it or the servers that are connected.
