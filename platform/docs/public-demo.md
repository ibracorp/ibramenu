# Host a public demo

`ibramenu public-demo` is a demo that strangers can open. Use it to show IBRAMENU on a website.
For a look around on your own computer, [the demo](demo.md) is all you need.

## What it does

- **Every visitor gets a demo of their own.** A visitor selects **Start the demo**, and IBRAMENU
  starts a separate `ibramenu demo` for them. Nobody sees what anyone else does or types.
- **A demo resets.** It ends after 30 minutes, or after 10 minutes without a request. Its program
  is stopped and its files are deleted. A strip on every page says how long is left.
- **Only so many run at once,** 10 unless you change it. When all are taken, a visitor sees
  "The demo is busy" and when the next one frees up, and the page checks again by itself.
- **It expects hostile visitors.** One address gets at most 2 demos, a limited number of requests
  a second, and requests of at most 256 KB. A whole IPv6 network (a /64, which is what one home
  or one rented server has) counts as one address. A demo is only started from the start page
  itself, not by another website. A demo that takes more than 300 MB of memory or 64 MB
  of disk is stopped. One demo normally takes about 60 MB of memory and 2 MB of disk.

Like every demo, it has no real servers, and it refuses whatever would bring one in or send
something out: connecting Proxmox or a backup server, adding a Linux server, alerts, changing
the account, backups and restores.

## Where to run it

Treat the machine that runs a public demo as one that strangers may break into, however unlikely.

- **Give it a machine of its own:** a small virtual machine or a cheap cloud server with nothing
  else on it. A virtual machine keeps strangers further from your other systems than a container
  does. Never run it beside a real IBRAMENU or on a server you care about.
- **Wall that machine off.** It needs to reach the internet for its tunnel and its updates. It
  must not reach your other machines, your management network or your VPN. Test that from inside
  the machine before the demo goes public.
- **Keep it empty:** no SSH keys, passwords or tokens that open anything else.
- **Put HTTPS in front,** and don't open a port to the internet. A tunnel, such as Cloudflare
  Tunnel, connects outwards from the machine, hides its address and absorbs floods.

About 2 GB of memory and 2 processor cores are enough for 10 demos at once.

## Run it with Docker

The file [`packaging/public-demo/compose.yaml`](../packaging/public-demo/compose.yaml) runs the
public demo with tight limits and **without any way out to the internet**: its network is
internal to the machine.

```bash
mkdir ibramenu-demo && cd ibramenu-demo
curl -fsSLO https://raw.githubusercontent.com/ibracorp/ibramenu/v3.0.0-preview.2/platform/packaging/public-demo/compose.yaml
docker compose pull && docker compose up -d
curl -s http://172.31.250.2:8090/ | grep "Start the demo"
```

The last line prints the button of the start page. The demo answers on `http://172.31.250.2:8090`,
and only for programs on the same machine. Point your tunnel or reverse proxy, running on that
machine, at this address. With Cloudflare Tunnel, that's a published application route whose
service URL is `http://172.31.250.2:8090`.

The public demo itself speaks plain HTTP, because the tunnel or proxy in front does the
encrypting. Whatever is in front must set the `X-Forwarded-For` header, as tunnels and reverse
proxies do. The demo believes it only from the addresses in `IBRAMENU_TRUSTED_PROXIES`, which
the file sets to the machine itself. Without it, all visitors would count as one address and
share its limits.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `IBRAMENU_DEMO_PLACES` | `10` | How many demos run at once, from 1 to 200 |
| `IBRAMENU_DEMO_MINUTES` | `30` | After how many minutes a demo resets, from 5 to 240 |
| `IBRAMENU_TRUSTED_PROXIES` | none | The addresses your tunnel or reverse proxy calls from. See [Settings](settings.md#settings) |
| `IBRAMENU_LISTEN` | `127.0.0.1:8090` | Where the public demo listens. The image sets `0.0.0.0:8090` |

With Docker, put them in a file named `.env` beside `compose.yaml`. If you raise the number of
demos, raise `mem_limit` in the file too: allow 100 MB for each.

## Update, stop and remove it

```bash
docker compose pull && docker compose up -d    # update: running demos end
docker compose down                            # stop and remove
```

Nothing is kept between starts, so there is nothing to back up.

## What it does not do

- It doesn't keep bots out with a puzzle. A visitor has to select a button before a demo starts,
  which stops crawlers and link previews from taking the places.
- People behind one shared address, such as an office, share that address's 2 demos.
- It has only been run on test machines so far. See [What it does not do yet](limits.md).
