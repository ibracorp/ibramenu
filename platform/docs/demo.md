# Look around first: the demo

The demo is IBRAMENU with made-up servers: a small Proxmox cluster, three Linux servers, Docker
and a handful of apps. Start a guest, install updates, install an app or take one over from
IBRAMENU 2, and see what happens. Nothing reaches a real machine.

```bash
docker run --rm -p 8090:8090 ghcr.io/ibracorp/ibramenu:preview demo
```

Open `https://<address of the machine>:8090`. The browser warns the first time, as it does for an
installation, because the demo makes its own certificate. The sign-in page gives the name and
password. The image has the demo from the second preview on. From the code it is `make build`, then
`./bin/ibramenu demo`.

A demo is kept apart from a real installation:

- It never opens your data folder. It keeps its own database in a temporary folder and deletes
  it when it stops, so every start is a fresh demo.
- Its servers are stand-ins inside the program. You can't connect a Proxmox server or add a Linux
  server to a demo, and it never signs in to another machine or sends an alert.
- Every page says "Demo" under the top bar.

It listens like an installation does (see [Settings](settings.md#settings)), so it can run beside one on
another port: `IBRAMENU_LISTEN=127.0.0.1:8091 ./bin/ibramenu demo`. Everyone who can open it
signs in with the same account and sees what the others did, so don't put this demo on the
internet. For that there is [a public demo](public-demo.md), which gives every visitor a demo of
their own.
