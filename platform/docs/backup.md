# Back up and restore IBRAMENU

## Back up and restore from the web page

Open **Settings**, then the **Backup** tab.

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

**What was running when the backup was made is not picked up again.** A backup can hold a
workflow, a patch run or a single change that was still under way at that moment. After a
restore IBRAMENU ends all of them instead of carrying on, because that moment is long over: a
scheduled run ends as "Failed" and says why, the servers a patch run hadn't begun are skipped,
and alerts that were waiting are not sent. Home lists what was ended for three days, and the
audit log has a line for each and one for the restore itself, with who asked for it.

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

## Scheduled backups

At the top of the **Backup** tab, IBRAMENU can back itself up on the days you choose, at one
time of day, and keep the newest few. Each one is the same kind of file as a downloaded backup,
and is restored the same way.

1. Choose the days, the time, its time zone and how many backups to keep (7 unless you change it).
2. Choose a **password for scheduled backups** of at least 12 characters, and keep it in a
   password manager. Every scheduled backup is encrypted with it, and you need it to restore one.
3. Enter your account password, and a two-factor code if you use them, and save.

Good to know:

- **Back up now** makes one straight away. **Download** beside a saved backup gives you that file.
- After each new backup the oldest ones are deleted, down to the number you chose. Only files
  named `ibramenu-backup-DATE-TIME.ibramenu` are ever deleted. Anything else in the folder is left alone.
- If IBRAMENU was stopped at the planned time, it makes that backup once when it starts again.
- **Each backup is read back before it is kept.** IBRAMENU opens the new file with the saved
  password and checks it the way a restore would: the whole file decrypts, every part is there,
  and the database in it opens and passes its own check. Only then does the file get its name
  in the folder, and the page says "read back and checked". A file that doesn't pass is deleted
  and counts as a failed backup. This needs room for one more copy of the database in the data
  folder for a moment. It proves the file as the folder hands it back at that moment, not that
  the disk keeps it, so still keep a copy somewhere else.
- **A planned backup that fails is tried again the same day:** 15 minutes later, and an hour
  after that. The page says why it failed and when the next try is. An alert goes to every
  place that hears about **failed backups** at the first failure and, if all three tries fail,
  at the last one, and another says so when a later try worked: see [Alerts](alerts.md). After
  three tries, the next one is at the next planned time. A backup you start with **Back up
  now** is not tried again by itself.
- [Home](first-setup.md#the-home-page) shows each backup for a day, a failed one until the next
  one works, and says "Overdue" when a planned backup is two hours late without a reason.
- IBRAMENU keeps the password for scheduled backups itself, encrypted with the key file like
  the tokens of your servers. It is never shown again. Changing it only affects new backups.
- Every change of the plan, every backup and every download is in the audit log.

### Keep a copy somewhere else

Unless you change it, scheduled backups are saved in the folder `backups` of the data folder,
**on the same disk as IBRAMENU**. That protects you from a bad update or a mistake. It does
not help if the machine or its disk is lost, and the page says so until the folder is on another disk.

Two ways to get a copy off the machine:

- **Download** a saved backup from the page now and then, and keep it on another computer.
- Save them to another disk or a network share. Mount it on the machine that runs IBRAMENU, then
  point `IBRAMENU_BACKUP_DIR` at it:

```bash
# Docker: in compose.yaml, add the folder under "volumes" and set the folder's name
#   volumes:
#     - ibramenu-data:/data
#     - /mnt/nas/ibramenu:/backups
#   environment:
#     IBRAMENU_BACKUP_DIR: /backups
sudo chown 65532:65532 /mnt/nas/ibramenu
docker compose up -d

# Without Docker: allow the service to write there
sudo chown ibramenu:ibramenu /mnt/nas/ibramenu
sudo systemctl edit ibramenu
#   [Service]
#   Environment=IBRAMENU_BACKUP_DIR=/mnt/nas/ibramenu
#   ReadWritePaths=/mnt/nas/ibramenu
sudo systemctl restart ibramenu
```

The page then says the backups are on a different disk or share. IBRAMENU can't tell whether
that disk is inside the same machine, so make sure it isn't. The files are encrypted, so a share
that others can read is fine as long as the password stays private.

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
