# Back up and restore IBRAMENU

## Back up and restore from the web page

Open **Account**, then **Back up or restore IBRAMENU**.

**Download a backup** gives you one file, `ibramenu-backup-DATE.ibramenu`, with everything
IBRAMENU keeps: the account, the connections to Proxmox and Linux servers with their saved tokens,
schedules, the history, and the HTTPS certificate IBRAMENU made. Your guests, your apps and
their data are not in it. IBRAMENU keeps running meanwhile.

- You choose a **backup password** of at least 12 characters. The whole file is encrypted with
  it (AES-256, key from Argon2id), and nothing in it can be read without it. Whoever has the file
  and the password can reach your connected servers, so keep them in different places, and keep
  the password in a password manager. A lost backup password can't be recovered.
- IBRAMENU asks for your account password again, and for a two-factor code if you use them.
- Every download is in the audit log. No copy of the backup stays on the server.

**Restore from a backup** replaces everything IBRAMENU keeps with the contents of such a file.

1. Choose the file and enter its backup password, your current password, and tick the box.
2. IBRAMENU checks the file first. A wrong password, a damaged file or a backup from a newer
   version changes nothing.
3. IBRAMENU restarts by itself, which takes a few seconds, and everyone has to sign in again
   with the account from the backup.

The data from before the restore is kept in the folder `before-restore` of the data folder
until the next restore, in case you picked the wrong file. To go back to it, stop IBRAMENU, move
those files back to where they were, and start it again. Delete the folder once you're happy.

**Moving to a new machine, or starting again after a loss:** install IBRAMENU, open it, and on
the setup page choose **Restore from a backup instead**. It asks for the setup code from the
server's log, the file and its backup password. Things to know:

- The backup may be older than this IBRAMENU, not newer. Its database is updated at the restart.
- Linux servers find IBRAMENU by the address they were added with. If the new machine has another
  address, remove and add them again. Servers that were added after the backup was made are not
  known any more, so add those again too.
- Your browser may warn about the certificate once more, because the one from the backup
  replaces the one the new installation made. If you use your own certificate
  (`IBRAMENU_HTTPS_CERT`), it is not in the backup: it stays where you keep it.
- If the key file is kept outside the data folder (`IBRAMENU_KEY_FILE`), a restore replaces it
  there, and the backup contains it.

IBRAMENU does not make backups on a schedule yet, so download one after changes that matter.

## Back up the data folder by hand

The other way is to **back up** the whole data folder while IBRAMENU is stopped. It holds the database and the key
file, and you need both: without the key file, Proxmox connections have to be added again,
and two-factor codes have to be turned off with `ibramenu reset-password` and set up again.

```bash
# Docker
docker compose stop
docker run --rm -v ibramenu-data:/data:ro -v "$PWD":/backup alpine tar czf /backup/ibramenu-backup.tar.gz -C /data .
docker compose start

# Without Docker
sudo systemctl stop ibramenu
sudo tar czf ibramenu-backup.tar.gz -C /var/lib/ibramenu .
sudo systemctl start ibramenu
```

The Docker commands here are for the image, whose volume is `ibramenu-data`. If you built from
the code, the volume is `platform_ibramenu-data`: use that name instead.

The backup contains the key, so keep it as safe as a password.

**Restore** a backup into an empty data folder while IBRAMENU is stopped. Use the same version of
IBRAMENU that made the backup, or a newer one.

```bash
# Docker
docker compose down
docker volume rm ibramenu-data
docker compose create
docker run --rm -v ibramenu-data:/data -v "$PWD":/backup alpine sh -c "tar xzf /backup/ibramenu-backup.tar.gz -C /data && chown -R 65532:65532 /data"
docker compose start

# Without Docker
sudo systemctl stop ibramenu
sudo find /var/lib/ibramenu -mindepth 1 -delete
sudo tar xzf ibramenu-backup.tar.gz -C /var/lib/ibramenu
sudo chown -R ibramenu:ibramenu /var/lib/ibramenu
sudo systemctl start ibramenu
```

Your account, the Proxmox connections and the audit log come back. If you have no backup, a fresh
install only costs you the setup and adding the connections again, because IBRAMENU keeps nothing
else.
