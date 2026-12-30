# Proxmox Backup Server

The Backup Server page shows what a Proxmox Backup Server says about your
backups, so you don't have to open a second interface to know that they are
healthy:

- how full each datastore is, and when the server expects it to be full;
- the last garbage collection, and how much space deduplication saves;
- the verification and prune jobs: their schedule, their last run and how it went;
- the tasks that failed in the last seven days, such as a backup or a sync;
- on request, every backup in a datastore, grouped by guest, with whether it
  was verified, when, and whether it is protected or encrypted.

At the top it says what needs attention: a datastore that is 90% full or
can't be read, damaged chunks, a job that failed, a backup that failed in
the last day, and a datastore that nothing verifies on a schedule.

IBRAMENU only reads there. It never prunes, deletes, verifies or changes
anything on a backup server, and it has no way to: the page only uses
requests that read.

To connect one, create a token that can only look. Run these in the backup
server's shell, as root. The third command prints the token: `tokenid` is the
token ID and `value` is the secret, which is shown only once.

```sh
proxmox-backup-manager user create ibramenu@pbs
proxmox-backup-manager acl update / Audit --auth-id ibramenu@pbs
proxmox-backup-manager user generate-token ibramenu@pbs ibramenu
proxmox-backup-manager acl update / Audit --auth-id 'ibramenu@pbs!ibramenu'
```

The role Audit holds the privileges Sys.Audit and Datastore.Audit. In Proxmox
Backup Server a token never has more than its user, so both get the role.
Then open Backup Server in IBRAMENU, enter the address (port 8007 unless you
say otherwise), the token ID and the secret, and confirm the certificate's
fingerprint, which the backup server shows under Dashboard, Show Fingerprint.
The secret is saved encrypted, like the tokens of your Proxmox VE servers.

To limit IBRAMENU to one datastore, give the role on `/datastore/NAME`
instead of `/`. It then can't list the tasks, and the page says so.

Restoring is done from the Proxmox page, where a backup on a Proxmox Backup
Server storage is listed with the guest's other backups.
