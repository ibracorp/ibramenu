# Alerts

The **Alerts** page, under **Settings**, sends a message when something needs attention: to Discord, by email, to your phone through
ntfy, to Telegram, or to a webhook. Nothing is sent until you add a place there with **Add a place**. For each place you choose what it is told about:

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

**Send a test** sends a message now and says why if that fails. Do this once after adding a place.

If a place does not answer, IBRAMENU tries again after 30 seconds, 2 minutes and 10 minutes, and
then gives up on that alert. **Recent alerts** lists the last alerts with where each went, and why
one was not sent. An alert that waits when IBRAMENU stops is sent after the next start.

An alert names your servers and says what is wrong with them. Discord alerts pass through
Discord, and everyone who can read the channel sees them. Email travels like any other email.
ntfy alerts pass through the ntfy server, Telegram alerts through Telegram, and a webhook gets
them as they are.
IBRAMENU can only send an alert while it is running and can reach the internet, so it cannot tell
you that the computer it runs on is off.
