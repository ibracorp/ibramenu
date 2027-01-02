# Reach IBRAMENU away from home

IBRAMENU is made for your own network. To open it from somewhere else, on a phone or a laptop,
use one of the two ways below. **Never forward port 8090 from your router to the internet.**

| Way | For whom |
|---|---|
| [A VPN, such as Tailscale](#with-tailscale) | Recommended. Only your own devices can reach IBRAMENU at all |
| [A reverse proxy](#with-a-reverse-proxy) | You already run one for your other apps, and have a domain name |

Either way gives IBRAMENU an address with a certificate that browsers trust, so there is no
warning, and a phone can [install IBRAMENU like an app](first-setup.md#install-it-on-your-phone).

How far both have been tried: [What is proven](proven.md#ibramenu-itself). Please report what you find.

## With Tailscale

Tailscale is a VPN that connects your own devices to each other, wherever they are. It is free
for personal use. Nothing is opened to the internet.

1. Install Tailscale on the machine that runs IBRAMENU, and sign in. With Docker, that is the
   machine that runs Docker, not the container.

   ```bash
   curl -fsSL https://tailscale.com/install.sh | sh
   sudo tailscale up
   ```

   In a Proxmox container, Tailscale needs one more setting on the node first. Tailscale's own
   guide for LXC containers explains it.
2. Install the Tailscale app on your phone or laptop and sign in with the same account.
3. In Tailscale's admin console, on the **DNS** page, turn on **MagicDNS** and **HTTPS
   Certificates**. This gives the machine a name such as `homelab.example.ts.net`. That name is
   listed in a public record of certificates, so don't put anything private in it.
4. On the machine that runs IBRAMENU, let Tailscale pass that name on to IBRAMENU:

   ```bash
   sudo tailscale serve --bg https+insecure://localhost:8090
   ```

   It prints the address, such as `https://homelab.example.ts.net`. Open it on your phone while
   Tailscale is on. It keeps working after a reboot. `sudo tailscale serve status` shows it, and
   `sudo tailscale serve reset` turns it off.

`https+insecure` means only that Tailscale accepts the certificate IBRAMENU made for itself, on
the short way between the two programs on the same machine.

Without steps 3 and 4 it also works: open `https://<the machine's Tailscale address>:8090`. The
browser then warns once about IBRAMENU's own certificate, as it does at home.

Other VPNs, such as WireGuard on your router, work the same way: connect, then open IBRAMENU by
its address at home.

## With a reverse proxy

A reverse proxy such as Caddy, Traefik, Nginx Proxy Manager or SWAG receives the connection for a
name like `ibramenu.example.net`, adds HTTPS with a real certificate, and passes it on to
IBRAMENU. IBRAMENU works behind one as it is. It needs no WebSocket setting and no special path.

1. Point the proxy at `http://<address of IBRAMENU>:8090`.

   With Caddy, this is all of it:

   ```
   ibramenu.example.net {
       reverse_proxy 127.0.0.1:8090
   }
   ```

   In Nginx Proxy Manager, add a proxy host with the scheme `http`, the address of IBRAMENU and
   port `8090`, and request a certificate on its **SSL** page with **Force SSL** on.
2. Tell IBRAMENU the address the proxy calls from, with the setting `IBRAMENU_TRUSTED_PROXIES`,
   and restart it. Use `127.0.0.1` for a proxy on the same machine, or the network of the
   proxy's container, such as `172.18.0.0/16`. Wrong sign-in attempts are then counted for each
   person, not for everyone together.
   [Behind a reverse proxy](https.md#behind-a-reverse-proxy) has the details.
3. Decide who can reach the proxy. This matters most:
   - **Best:** only your network and your VPN can reach it. You get the name and the certificate,
     and nobody else gets a sign-in page.
   - **If it faces the internet,** everyone in the world can try to sign in. IBRAMENU can stop,
     change and delete your servers, so put a second sign-in in front of it at the proxy
     (Authelia, Authentik, or your proxy's access list), use a long password, and turn on
     [two-factor codes](people.md#your-password-and-two-factor-codes) for every account.

A tunnel service such as Cloudflare Tunnel counts as a reverse proxy that faces the internet:
the same advice applies.
