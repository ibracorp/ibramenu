# Alerts

The **Alerts** page, under **Settings**, sends a message when something needs attention: to Discord, by email, to your phone through
ntfy, to Telegram, or to a webhook. Nothing is sent until you add a place there with **Add a place**. For each place you choose what it is told about:

- **A backup fails**: any backup on a connected Proxmox server, whether a backup job, IBRAMENU or
  someone in Proxmox started it. A backup that ended with warnings was still made, and is not
  reported. Backups that failed before you turned this on are not reported either. A
  [scheduled backup of IBRAMENU itself](backup.md#scheduled-backups) that couldn't be saved, or
  couldn't be read back, is reported here too, and so is a later try that worked.
- **A Linux server stops responding**: its agent has not connected for 5 minutes. A reboot after
  updates is over before that, so it sends nothing.
- **A Proxmox server or node stops responding**: IBRAMENU cannot reach the server, or a node of
  the cluster is offline, for 3 minutes.
- **A Proxmox guest stops by itself**: a virtual machine or container was running and is
  stopped now, for 2 minutes, and Proxmox's list of recent tasks has no stop, shutdown, reboot,
  migration or backup for it in the last 15 minutes. So a guest you stop in IBRAMENU or in
  Proxmox sends nothing, and neither does one you shut down from its Linux server's tile, and one that crashed, ran out of memory or was shut down from inside
  does. You are told again when it runs. Guests that stopped while IBRAMENU was off are not
  reported.
- **A disk is nearly full**: a disk of a Linux server, or a storage of a Proxmox server, is 90%
  full or more for 5 minutes. You are told again when it is below 85%. Every disk of the server
  itself counts, not only the one it starts from, and so does a disk that has almost no room
  left for new files, however much space is free. Network shares are left out.
- **A scheduled check finds a problem**: the alert lists what needs attention. This is how you
  hear of a full disk, a failed service or security updates, so add a
  [scheduled check](maintenance.md#scheduled-checks) for them. A check that you start with Run now is reported too.
- **A patch window or workflow has a problem**: it failed, was missed, or left a server that needs
  a reboot or other attention. One that went through without trouble sends nothing. A run of
  either kind, or a check, that [hangs](maintenance.md#when-a-run-hangs) is reported once.
- **An app stops working**: an app that you installed from the catalogue worked, and for 3
  minutes now one of its containers is stopped or it no longer answers on its server. You are
  told again when it works. IBRAMENU asks each server once a minute. An app that you changed,
  stopped or removed from IBRAMENU within the last 15 minutes says nothing, and neither does
  one on a server that is offline, which has its own alert. This needs `"docker": "read-only"`
  or more on the server and an agent of 3.0.0-preview.3 or newer. Containers that are not an
  app from the catalogue are not watched.

- **IBRAMENU's HTTPS certificate is about to run out**: [your own certificate](https.md) ends
  within 14 days, again within 3 days, and when it has ended. The certificate that IBRAMENU
  makes for itself is renewed without your help and never alerts.
- **Someone may be guessing a password**: one account got 20 wrong passwords within an hour,
  from any number of addresses. Once per bout of guessing. [What IBRAMENU does then](how-it-works.md)
- **A new IBRAMENU version is out**: once per version, with a link to what is new. This needs
  the daily [look for a new version](update.md), which is on unless you turned it off.
- **The weekly summary**: see below.

A place you added before these existed keeps what it had: tick the new ones under **Change**.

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

**Phone notification (ntfy).** [ntfy](https://ntfy.sh) sends a push notification to its app on
Android and iPhone, free and without an account. Install the app, subscribe to a topic, and
enter the same topic on the Alerts page. IBRAMENU suggests a topic that is hard to guess, which
matters: on the public server ntfy.sh, anyone who knows the topic can read what is sent to it.
The topic is encrypted with the key file and never shown again. If you run your own ntfy
server, enter its address, such as `http://192.168.1.20:8080`, and an access token (it starts
with `tk_`) if the server asks for one. The topic and token are only ever sent to the server you
entered them for: change the server and IBRAMENU asks for them again. A problem arrives with high
priority, and everything else with the normal one.

**Telegram.** Alerts come from a bot of your own. In Telegram, open a chat with **@BotFather**,
send `/newbot`, answer its two questions and copy the token it gives you. Then open your new bot
and send it any message, or add it to a group and write something there. On the Alerts page,
paste the token and select **Find my chat**: IBRAMENU asks Telegram which chats wrote to the bot
and fills in the chat ID. You can also type the chat ID yourself: a number, which starts with a
minus sign for a group, or the `@name` of a public channel where the bot is an administrator.
Find my chat doesn't work for a bot that another program already reads messages from, so give
IBRAMENU a bot of its own. The token is encrypted with the key file and never shown again.

**Webhook.** IBRAMENU posts each alert as JSON to an address you choose, with `https://` or
`http://`, on the internet or on your own network. Examples:

- Home Assistant: an automation with a **Webhook** trigger,
  `http://homeassistant.local:8123/api/webhook/your-webhook-id`. The fields arrive as
  `trigger.json.title`, `trigger.json.message` and so on.
- Gotify: `https://gotify.example.com/message?token=YOUR_APP_TOKEN`.
- Slack and Mattermost: the address of an incoming webhook.

The body has `title`, `message` (the details, one per line), `text` (title and details
together), `lines` (the details as a list), `level` (`problem`, `recovered` or `info`), `kind`
(what it is about, such as `backup` or `linux`), `priority` (8 for a problem, otherwise 4),
`time` (Unix time) and `source` (`IBRAMENU`). Any answer from 200 to 299 counts as delivered.
The address can hold a token, so it is encrypted with the key file, and the page only ever shows
the server's name. IBRAMENU doesn't follow redirects, never shows what the other side answered,
and refuses link-local addresses (169.254.x.x). For Discord, add a Discord channel instead.

## The link back and the weekly summary

Each alert carries a link to the page in IBRAMENU that shows more: a phone notification opens
it when you tap it, a Discord title is the link, and an email and a Telegram message end with
it. IBRAMENU can't know by itself which address you reach it at, so it takes the address of the
browser that adds the first place. If that is not the address your phone uses, change it under
**Link and weekly summary**, or empty the field to send no link. A webhook gets it as `link`.

The **weekly summary** goes to the places that have it ticked, on Monday at 08:00 unless you
choose another day and time there. The time is in the time zone of the browser that saved it.
It lists what needs attention on each server, how many servers are connected, pending updates,
running guests, the latest backup that worked and how many alerts the week had. It reads the
same as the Home page. **Send a summary now** sends one right away, to see what it looks like.
If IBRAMENU was off at the time, the summary is sent when it is back, up to a day late.

**Send a test** sends a message now and says why if that fails. Do this once after adding a place.

If a place does not answer, IBRAMENU tries again after 30 seconds, 2 minutes and 10 minutes, then
every half hour, for a day after the alert was raised. Only then does it give up on that alert,
so an internet or mail outage of some hours loses nothing. An alert that arrives more than 15
minutes late ends with a line that says when it happened. While alerts are waiting, and for a
day after one was given up, the Home page says so. **Recent alerts** lists the last alerts with
where each went, and why one was not sent. An alert that waits when IBRAMENU stops is sent after
the next start.

An alert names your servers and says what is wrong with them. Discord alerts pass through
Discord, and everyone who can read the channel sees them. Email travels like any other email.
ntfy alerts pass through the ntfy server, Telegram alerts through Telegram, and a webhook gets
them as they are.
IBRAMENU can only send an alert while it is running and can reach the internet, so it cannot tell
you that the computer it runs on is off.
