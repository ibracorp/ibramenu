# Alerts

The **Alerts** page, under **Settings**, sends a message to Discord or by email when something needs attention. Nothing
is sent until you add a place there. For each place you choose what it is told about:

- **A backup fails**: any backup on a connected Proxmox server, whether a backup job, IBRAMENU or
  someone in Proxmox started it. A backup that ended with warnings was still made, and is not
  reported. Backups that failed before you turned this on are not reported either. A
  [scheduled backup of IBRAMENU itself](backup.md#scheduled-backups) that couldn't be saved is
  reported here too.
- **A Linux server stops responding**: its agent has not connected for 5 minutes. A reboot after
  updates is over before that, so it sends nothing.
- **A Proxmox server or node stops responding**: IBRAMENU cannot reach the server, or a node of
  the cluster is offline, for 3 minutes.
- **A scheduled check finds a problem**: the alert lists what needs attention. This is how you
  hear of a full disk, a failed service or security updates, so add a
  [scheduled check](maintenance.md#scheduled-checks) for them. A check that you start with Run now is reported too.
- **A patch window or workflow has a problem**: it failed, was missed, or left a server that needs
  a reboot or other attention. One that went through without trouble sends nothing.

Each problem is sent once, not once a minute. When a server or node is back, you are told that as
well, with how long it was away. IBRAMENU looks once a minute. After a restart of IBRAMENU it
starts counting again, so servers that were silent while it was off are not all reported at once.

**Discord.** In Discord, hover over the channel, select the cog (Edit Channel), then Integrations,
Webhooks, New Webhook, and Copy Webhook URL. Paste that on the Alerts page. Only addresses at
discord.com are accepted. Anyone who has the address can post to the channel, so IBRAMENU
encrypts it with the key file and never shows it again.

**Email.** Enter your provider's outgoing mail server (SMTP), such as `smtp.gmail.com`, with
STARTTLS on port 587 or TLS on port 465, your user name, and the address to send from and to.
Gmail, Outlook, iCloud and most others want an **app password** here, which you create in the
security settings of your account. The password is encrypted with the key file and never shown
again. It is only ever sent to the mail server you entered it for: change the server or the user
name and IBRAMENU asks for it again. IBRAMENU does not send a password over an unencrypted
connection, and it does not accept a mail server whose certificate your system does not trust.
"None" is for a relay on your own network that asks for no sign-in.

**Send a test** sends a message now and says why if that fails. Do this once after adding a place.

If a place does not answer, IBRAMENU tries again after 30 seconds, 2 minutes and 10 minutes, and
then gives up on that alert. **Recent alerts** lists the last alerts with where each went, and why
one was not sent. An alert that waits when IBRAMENU stops is sent after the next start.

An alert names your servers and says what is wrong with them. Discord alerts pass through
Discord, and everyone who can read the channel sees them. Email travels like any other email.
IBRAMENU can only send an alert while it is running and can reach the internet, so it cannot tell
you that the computer it runs on is off.
