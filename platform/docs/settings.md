# Settings

| Setting | Default | What it does |
|---|---|---|
| `IBRAMENU_LISTEN` | `127.0.0.1:8090` | Address and port of the web interface |
| `IBRAMENU_DATA_DIR` | `data` | Folder that holds the database |
| `IBRAMENU_AGENT_LISTEN` | `0.0.0.0:8443` | Address and port that the agents of Linux servers call. `off` turns it off |
| `IBRAMENU_AGENT_DIR` | `agents` beside the program | Folder with the agent programs that Linux servers download |
| `IBRAMENU_BACKUP_DIR` | `backups` in the data folder | Folder for the scheduled backups of IBRAMENU itself. Point it at another disk or a network share: see [Keep a copy somewhere else](backup.md#keep-a-copy-somewhere-else) |
| `IBRAMENU_KEY_FILE` | `secret.key` in the data folder | Key that encrypts saved API tokens. Keep it elsewhere if copies of the data folder must not contain it |
| `IBRAMENU_HTTPS` | `on` | `off` turns IBRAMENU's own HTTPS off. See [HTTPS](https.md#https) |
| `IBRAMENU_HTTPS_CERT`, `IBRAMENU_HTTPS_KEY` | none | Your own certificate (with its chain) and its key, as PEM files. Without them IBRAMENU makes a certificate for itself |
| `IBRAMENU_HTTPS_ALWAYS` | `off` | `on` tells browsers to always use HTTPS for IBRAMENU's name, on every port, for 30 days. Needs your own certificate. See [Make browsers always use HTTPS](https.md#make-browsers-always-use-https) |
| `IBRAMENU_HTTPS_NAMES` | none | More names and addresses for the certificate that IBRAMENU makes, separated by commas, such as `ibramenu.lan,192.168.1.20` |
| `IBRAMENU_KEEP_HISTORY_DAYS` | `90` | How many days finished jobs, patch runs and create runs stay on the Activity page, with what the servers printed. `0` keeps them forever |
| `IBRAMENU_KEEP_AUDIT_DAYS` | `365` | How many days the audit log goes back. `0` keeps it forever |
| `IBRAMENU_SIGN_OUT_AFTER_MINUTES` | `0` | Signs people out after this many minutes without a click, a key or a touch, from `5` to `10080`. `0` leaves them signed in for the seven days of a sign-in. See [How sign-in works](how-it-works.md#how-sign-in-works) |
| `IBRAMENU_UPDATE_CHECK` | `on` | `off` stops the daily look at GitHub for a newer version of IBRAMENU. See [Update](update.md#when-there-is-a-new-version) |
| `IBRAMENU_TRUSTED_PROXIES` | none | Addresses or networks of your reverse proxies, separated by commas, such as `127.0.0.1,172.18.0.0/16`. Only from these is the `X-Forwarded-For` header believed |

A [public demo](public-demo.md#settings) has two settings of its own.

The container image and the service file set the first two for you. Started by hand, as with
`make run`, only the machine itself can open it.

Where settings go:

- **Docker:** in a file named `.env` beside `compose.yaml`, one `NAME=value` on a line, followed
  by `docker compose up -d`. The compose file passes on the settings it knows, so after an update
  that brings a new setting, download `compose.yaml` again.
- **Without Docker:** `sudo systemctl edit ibramenu`, then lines such as
  `Environment=IBRAMENU_LISTEN=127.0.0.1:8090` under `[Service]`, followed by
  `sudo systemctl restart ibramenu`. An update keeps them.
