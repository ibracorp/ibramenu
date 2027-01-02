import { useCallback, useEffect, useState } from "react";
import { useCan } from "./Role";
import {
  listAlerts,
  removeAlertChannel,
  saveAlertChannel,
  saveAlertSettings,
  sendSummaryNow,
  telegramChats,
  testAlertChannel,
  type Alert,
  type AlertChannel,
  type AlertChannelRequest,
  type AlertDelivery,
  type AlertEvent,
  type AlertKind,
  type Alerts,
  type AlertSettings,
  type EmailSettings,
  type TelegramChat,
} from "./api";
import { Field, Form } from "./Form";
import { formatTime } from "./format";
import { Menu } from "./Menu";

const refreshEvery = 10_000; // milliseconds

const eventWords: Record<AlertEvent, [name: string, short: string, hint: string]> = {
  backup: ["A backup fails", "failed backups", "any backup on a connected Proxmox server, whether a backup job, IBRAMENU or someone in Proxmox started it, and a scheduled backup of IBRAMENU itself"],
  linux: [
    "A Linux server stops responding",
    "Linux servers that stop responding",
    "its agent hasn't connected for 5 minutes; you're told again when it's back",
  ],
  proxmox: [
    "A Proxmox server or node stops responding",
    "Proxmox servers and nodes that stop responding",
    "unreachable or offline for 3 minutes; you're told again when it's back",
  ],
  guest: [
    "A Proxmox guest stops by itself",
    "guests that stop by themselves",
    "it was running and nobody stopped it from IBRAMENU or Proxmox; you're told again when it runs",
  ],
  disk: ["A disk is nearly full", "disks that are nearly full", "a disk of a Linux server or a Proxmox storage at 90% or more, or a disk with almost no room for new files; you're told again when it has room"],
  check: [
    "A scheduled check finds a problem",
    "scheduled checks that find a problem",
    "low disk space, failed services, security updates and more, from the checks you set up on the Maintenance page",
  ],
  patch: ["A patch window or workflow has a problem", "patch windows and workflows with a problem", "it failed, was missed, or left a server that needs a reboot"],
  app: [
    "An app stops working",
    "apps that stop working",
    "an app from the catalogue that worked has a stopped container or no longer answers, and nobody changed it from IBRAMENU; you're told again when it works",
  ],
  certificate: [
    "IBRAMENU's HTTPS certificate is about to run out",
    "an HTTPS certificate that is about to run out",
    "your own certificate, 14 and 3 days before it ends; the one IBRAMENU makes renews itself",
  ],
  signin: [
    "Someone may be guessing a password",
    "password guessing",
    "one account gets 20 wrong passwords within an hour, from any number of addresses",
  ],
  version: ["A new IBRAMENU version is out", "new IBRAMENU versions", "once per version, with a link to what's new"],
  summary: ["The weekly summary", "the weekly summary", "once a week: what needs attention, pending updates, backups and the week's alerts"],
};
const eventNames = Object.keys(eventWords) as AlertEvent[];

/** What each kind of place is called: on its card, in the Add menu, on the form's button, and after a test. */
const kindWords: Record<AlertKind, { name: string; choice: string; button: string; tested: string }> = {
  discord: { name: "Discord", choice: "Discord channel", button: "Add Discord channel", tested: "Check the Discord channel." },
  email: { name: "Email", choice: "Email", button: "Add email", tested: "Check the inbox, and the spam folder if it isn't there." },
  ntfy: { name: "ntfy", choice: "Phone notification (ntfy)", button: "Add ntfy", tested: "Check your phone." },
  telegram: { name: "Telegram", choice: "Telegram", button: "Add Telegram", tested: "Check the Telegram chat." },
  webhook: { name: "Webhook", choice: "Webhook (Home Assistant, Gotify, Slack)", button: "Add webhook", tested: "Check that it arrived." },
};
const kindNames = Object.keys(kindWords) as AlertKind[];

/** Says where a channel sends to, without anything secret. */
export function placeText(channel: AlertChannel): string {
  if (channel.email) return `Emails ${channel.email.to.join(", ")} through ${channel.email.host}, port ${channel.email.port}`;
  if (channel.ntfy) return `Sends notifications through ${channel.ntfy.server.replace(/^https?:\/\//, "")}`;
  if (channel.telegram) return `Messages Telegram chat ${channel.telegram.chat}`;
  if (channel.kind === "webhook") return `Posts to a webhook${channel.webhook?.host ? ` at ${channel.webhook.host}` : ""}`;
  return "Posts to a Discord channel";
}

/** A topic that nobody guesses, such as "ibramenu-k3v9x2m4q7". */
export function newTopic(): string {
  const signs = "abcdefghijkmnpqrstuvwxyz23456789";
  const picked = crypto.getRandomValues(new Uint8Array(12));
  return "ibramenu-" + Array.from(picked, (n) => signs[n % signs.length]).join("");
}

const securityWords: [value: EmailSettings["security"], words: string, port: number][] = [
  ["starttls", "STARTTLS (usually port 587)", 587],
  ["tls", "TLS (usually port 465)", 465],
  ["none", "None (a relay on your own network, usually port 25)", 25],
];

/** Says what a channel is told about, such as "failed backups and Linux servers that stop responding". */
export function eventsText(events: AlertEvent[]): string {
  if (eventNames.every((name) => events.includes(name))) return "everything";
  const words = eventNames.filter((name) => events.includes(name)).map((name) => eventWords[name][1]);
  return words.length < 2 ? (words[0] ?? "") : `${words.slice(0, -1).join(", ")} and ${words.at(-1)}`;
}

/** Says how an alert went to one channel. */
export function deliveryText(delivery: AlertDelivery): string {
  if (delivery.state === "sent") return "Sent";
  if (delivery.state === "pending") return delivery.detail ? `Not sent yet. IBRAMENU keeps trying for a day. ${delivery.detail}` : "Sending…";
  return delivery.detail ? `Not sent. ${delivery.detail}` : "Not sent";
}

const deliveryClass = (delivery: AlertDelivery) => (delivery.state === "sent" ? "good" : delivery.state === "pending" ? "muted" : "bad");

/** Reads the addresses that a person typed, separated by commas, spaces or lines. */
export const addresses = (typed: string) => typed.split(/[\s,;]+/).filter(Boolean);

export function AlertsPage() {
  const can = useCan();
  const [data, setData] = useState<Alerts>();
  const [problem, setProblem] = useState("");
  const [adding, setAdding] = useState<AlertKind>();

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const answer = await listAlerts(signal);
      if (signal?.aborted) return;
      setData(answer);
      setProblem("");
    } catch (error) {
      if (!signal?.aborted) setProblem((error as Error).message);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    const timer = setInterval(() => void load(controller.signal), refreshEvery);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  }, [load]);

  return (
    <>
      <h1>Alerts</h1>
      <p className="muted">
        Hear on your phone, in a chat or by email when something needs attention: a backup that failed, a server or guest that stopped, a disk that filled up. Each alert is sent once, and you&apos;re told again when it&apos;s over.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {data ? `This may be out of date. ${problem}` : problem}
        </p>
      )}
      {!data && !problem && <p role="status" className="working">Loading…</p>}
      {data && (
        <>
          <div className="row section-head">
            <h2>Where alerts are sent</h2>
            {can.admin && (
              <Menu label="Add a place" listLabel="Send alerts to" choices={kindNames.map((kind) => [kindWords[kind].choice, () => setAdding(kind)])} />
            )}
          </div>
          {adding && (
            <ChannelForm
              key={adding}
              kind={adding}
              onCancel={() => setAdding(undefined)}
              onSaved={async () => {
                setAdding(undefined);
                await load();
              }}
            />
          )}
          {data.channels.length === 0 ? (
            <p className="empty">
              Nowhere yet, so no alerts are sent. {can.admin ? "Use Add a place to send them to your phone, a chat or your inbox." : "An administrator can add a place to send them to."}
            </p>
          ) : (
            <ul className="cards pair">
              {data.channels.map((channel) => (
                <ChannelCard key={channel.id} channel={channel} onChanged={load} />
              ))}
            </ul>
          )}
          <SettingsSection settings={data.settings} onChanged={load} />
          <h2>Recent alerts</h2>
          {data.alerts.length === 0 ? (
            <p className="empty">No alerts yet.</p>
          ) : (
            <ul className="cards" aria-label="Recent alerts">
              {data.alerts.map((alert) => (
                <AlertRow key={alert.id} alert={alert} />
              ))}
            </ul>
          )}
        </>
      )}
    </>
  );
}

function AlertRow({ alert }: { alert: Alert }) {
  return (
    <li>
      <div className="row">
        <strong className={alert.level === "recovered" ? "good" : alert.level === "info" ? undefined : "bad"}>{alert.title}</strong>
        <span className="muted">{formatTime(alert.at)}</span>
      </div>
      {alert.lines.length > 0 && (
        <ul className="plain">
          {alert.lines.map((line, index) => (
            <li key={index}>{line}</li>
          ))}
        </ul>
      )}
      {alert.deliveries.map((delivery, index) => (
        <p key={index} className={deliveryClass(delivery)}>
          {delivery.channel}: {deliveryText(delivery)}
        </p>
      ))}
    </li>
  );
}

const dayNames = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

/** The time zone of this browser, such as "Australia/Sydney". */
const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

/** Says when the weekly summary goes out, such as "Monday at 08:00 (Australia/Sydney)". */
export function summaryText(settings: AlertSettings): string {
  return `${dayNames[settings.summaryDay] ?? "Monday"} at ${settings.summaryTime} (${settings.zone || "UTC"})`;
}

function SettingsSection({ settings, onChanged }: { settings: AlertSettings; onChanged: () => Promise<void> }) {
  const can = useCan();
  const [changing, setChanging] = useState(false);
  return (
    <>
      <div className="row section-head">
        <h2>Link and weekly summary</h2>
        {can.admin && (
          <button type="button" aria-expanded={changing} onClick={() => setChanging(!changing)}>
            Change
          </button>
        )}
      </div>
      <p>
        {settings.address ? (
          <>
            Each alert links back to <strong>{settings.address}</strong>.
          </>
        ) : (
          "Alerts carry no link back to IBRAMENU yet."
        )}{" "}
        The weekly summary goes out on {summaryText(settings)} to the places that have it ticked.
      </p>
      {changing && (
        <SettingsForm
          settings={settings}
          onSaved={async () => {
            setChanging(false);
            await onChanged();
          }}
        />
      )}
    </>
  );
}

function SettingsForm({ settings, onSaved }: { settings: AlertSettings; onSaved: () => Promise<void> }) {
  // Where this browser has IBRAMENU open is the best guess for a link.
  const [address, setAddress] = useState(settings.address || window.location.origin);
  const [day, setDay] = useState(settings.summaryDay);
  const [time, setTime] = useState(settings.summaryTime);
  const [sending, setSending] = useState(false);
  const [sent, setSent] = useState("");
  const [problem, setProblem] = useState("");
  // The saved time zone stays, unless the person picks the one of this browser.
  const here = browserZone();
  const [zone, setZone] = useState(settings.zone || here);

  async function sendNow() {
    if (sending) return;
    setSending(true);
    setSent("");
    setProblem("");
    try {
      await sendSummaryNow();
      setSent("Summary sent to the places that have it ticked.");
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setSending(false);
    }
  }

  return (
    <Form
      button="Save"
      onSend={async () => {
        await saveAlertSettings({ address: address.trim(), summaryDay: day, summaryTime: time, zone });
        await onSaved();
      }}
      extra={
        <button type="button" aria-disabled={sending} onClick={() => void sendNow()}>
          {sending ? "Sending…" : "Send a summary now"}
        </button>
      }
    >
      <Field
        name="alert-settings-address"
        label="Address of IBRAMENU"
        type="url"
        value={address}
        required={false}
        autoComplete="off"
        spellCheck={false}
        onChange={(event) => setAddress(event.target.value)}
        hint="The address you open IBRAMENU at, as your phone reaches it. Each alert links to the page that shows more. Leave it empty for no link."
      />
      <div className="field">
        <label htmlFor="alert-settings-day">Weekly summary on</label>
        <select id="alert-settings-day" value={day} onChange={(event) => setDay(Number(event.target.value))}>
          {dayNames.map((name, index) => (
            <option key={name} value={index}>
              {name}
            </option>
          ))}
        </select>
      </div>
      <Field
        name="alert-settings-time"
        label="At"
        type="time"
        className="short"
        value={time}
        onChange={(event) => setTime(event.target.value)}
        hint={settings.zone && settings.zone !== here ? undefined : `In your browser's time zone, ${zone}.`}
      />
      {settings.zone && settings.zone !== here && (
        <div className="field">
          <label htmlFor="alert-settings-zone">Time zone</label>
          <select id="alert-settings-zone" value={zone} onChange={(event) => setZone(event.target.value)}>
            <option value={settings.zone}>{settings.zone}</option>
            <option value={here}>{here} (this browser)</option>
          </select>
        </div>
      )}
      {sent && (
        <p role="status" className="good">
          {sent}
        </p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </Form>
  );
}

interface CardProps {
  channel: AlertChannel;
  onChanged: () => Promise<void>;
}

function ChannelCard({ channel, onChanged }: CardProps) {
  const [changing, setChanging] = useState(false);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState("");
  const [tested, setTested] = useState(false);
  const can = useCan();
  const email = channel.email;

  async function act(what: string, change: () => Promise<unknown>) {
    if (busy) return;
    setBusy(what);
    setProblem("");
    setTested(false);
    try {
      await change();
      if (what === "test") setTested(true);
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy("");
    }
  }

  // Everything but the secret, which the server keeps when none is sent.
  const asRequest = (enabled: boolean): AlertChannelRequest => ({
    name: channel.name,
    kind: channel.kind,
    enabled,
    events: channel.events,
    email,
    ntfy: channel.ntfy,
    telegram: channel.telegram,
  });

  return (
    <li>
      <div className="row">
        <strong>{channel.name}</strong>
        <span className="note">{kindWords[channel.kind]?.name ?? channel.kind}</span>
        {can.admin && (
          <>
            <button type="button" aria-label={`Send a test to ${channel.name}`} aria-disabled={busy !== ""} onClick={() => void act("test", () => testAlertChannel(channel.id))}>
              {busy === "test" ? "Sending…" : "Send a test"}
            </button>
            <button
              type="button"
              aria-label={`${channel.enabled ? "Turn off" : "Turn on"} ${channel.name}`}
              onClick={() => void act("switch", () => saveAlertChannel(asRequest(!channel.enabled), channel.id))}
            >
              {channel.enabled ? "Turn off" : "Turn on"}
            </button>
            <button type="button" aria-label={`Change ${channel.name}`} aria-expanded={changing} onClick={() => setChanging(!changing)}>
              Change
            </button>
            <button type="button" className="quiet" aria-label={`Remove ${channel.name}`} onClick={() => setAsking(true)}>
              Remove
            </button>
          </>
        )}
      </div>
      <p>
        {placeText(channel)} about {eventsText(channel.events)}.
      </p>
      {channel.enabled ? <p className="good">On.</p> : <p className="muted">Off. Nothing is sent here until you turn it on.</p>}
      {channel.last && (
        <p className={deliveryClass(channel.last)}>
          Last alert, {formatTime(channel.last.at ?? 0)}: {deliveryText(channel.last)}
        </p>
      )}
      {tested && (
        <p role="status" className="good">
          Test sent. {kindWords[channel.kind]?.tested}
        </p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {asking && (
        <div className="confirm ask">
          <p>Remove {channel.name}? No more alerts are sent there. The list of recent alerts stays.</p>
          <div className="row">
            <button type="button" className="danger" onClick={() => void act("remove", () => removeAlertChannel(channel.id))}>
              Yes, remove
            </button>
            <button type="button" onClick={() => setAsking(false)}>
              No, keep it
            </button>
          </div>
        </div>
      )}
      {changing && (
        <div className="confirm">
          <ChannelForm
            kind={channel.kind}
            channel={channel}
            onSaved={async () => {
              setChanging(false);
              await onChanged();
            }}
          />
        </div>
      )}
    </li>
  );
}

interface FormProps {
  kind: AlertKind;
  /** The channel to change. Left out: a new one. */
  channel?: AlertChannel;
  onSaved: () => Promise<void>;
  /** Closes the form of a new channel without saving. */
  onCancel?: () => void;
}

const nameHints: Record<AlertKind, string> = {
  discord: "Such as “Homelab Discord”.",
  email: "Such as “My email”.",
  ntfy: "Such as “My phone”.",
  telegram: "Such as “Telegram”.",
  webhook: "Such as “Home Assistant”.",
};

const privacy: Record<AlertKind, string> = {
  discord: "They pass through Discord, and everyone who can read the channel sees them.",
  email: "They travel like any other email, so send them to an inbox you trust.",
  ntfy: "They pass through the ntfy server, and anyone who knows the topic can read them, so keep the topic to yourself.",
  telegram: "They pass through Telegram, and everyone in the chat sees them.",
  webhook: "They go to that address as they are, so use one you trust.",
};

function ChannelForm({ kind, channel, onSaved, onCancel }: FormProps) {
  const discord = kind === "discord";
  const [server, setServer] = useState(channel?.ntfy?.server ?? "https://ntfy.sh");
  // A new topic is suggested, because on a public server its name is all that keeps it private.
  const [topic, setTopic] = useState(() => (channel || kind !== "ntfy" ? "" : newTopic()));
  const [token, setToken] = useState("");
  const [chat, setChat] = useState(channel?.telegram?.chat ?? "");
  const [chats, setChats] = useState<TelegramChat[]>();
  const [finding, setFinding] = useState(false);
  const [findProblem, setFindProblem] = useState("");
  // A saved topic and token only go to the server they were entered for.
  const serverMoved = channel?.ntfy !== undefined && channel.ntfy.server !== server.trim().replace(/\/+$/, "").toLowerCase();

  const foundOne = chats?.length === 1 ? chats[0] : undefined;

  async function findChats() {
    if (finding) return;
    setFinding(true);
    setFindProblem("");
    setChats(undefined);
    try {
      const found = (await telegramChats(token.trim())).chats;
      setChats(found);
      const only = found.length === 1 ? found[0] : undefined;
      if (only) setChat(only.id);
    } catch (error) {
      setFindProblem((error as Error).message);
    } finally {
      setFinding(false);
    }
  }

  const [name, setName] = useState(channel?.name ?? "");
  const [enabled, setEnabled] = useState(channel?.enabled ?? true);
  const [events, setEvents] = useState<AlertEvent[]>(channel?.events ?? eventNames);
  const [webhook, setWebhook] = useState("");
  const [email, setEmail] = useState<EmailSettings>(
    channel?.email ?? { host: "", port: 587, security: "starttls", username: "", from: "", to: [] },
  );
  const [to, setTo] = useState((channel?.email?.to ?? []).join(", "));
  const [password, setPassword] = useState("");
  const set = (change: Partial<EmailSettings>) => setEmail((old) => ({ ...old, ...change }));
  // Each field needs a name of its own, because several forms can be open.
  const field = (part: string) => `alert-${channel?.id ?? "new"}-${kind}-${part}`;
  // The saved password only goes to the mail server it was entered for.
  const moved =
    channel?.email !== undefined &&
    (channel.email.host !== email.host.trim().toLowerCase() ||
      channel.email.port !== email.port ||
      channel.email.security !== email.security ||
      channel.email.username !== email.username.trim());
  const savedPassword = Boolean(channel?.email?.username) && !moved;

  async function send() {
    // A new place also says which time zone the weekly summary is in, until someone chooses one.
    const common = { name, kind, enabled, events, zone: channel ? undefined : browserZone() };
    await saveAlertChannel(
      discord || kind === "webhook"
        ? { ...common, webhook: webhook.trim() || undefined }
        : kind === "ntfy"
          ? { ...common, ntfy: { server: server.trim() }, topic: topic.trim() || undefined, token: token.trim() || undefined }
          : kind === "telegram"
            ? { ...common, telegram: { chat: chat.trim() }, token: token.trim() || undefined }
            : {
                ...common,
                // Nobody signs in over a connection that isn't encrypted.
            email: { ...email, username: email.security === "none" ? "" : email.username.trim(), to: addresses(to) },
            password: password || undefined,
          },
      channel?.id,
    );
    await onSaved();
  }

  return (
    <Form
      button={channel ? "Save changes" : kindWords[kind].button}
      onSend={send}
      extra={
        onCancel && (
          <button type="button" onClick={onCancel}>
            Cancel
          </button>
        )
      }
    >
      {kind === "ntfy" && !channel && (
        <>
          <p>ntfy sends a notification straight to your phone, free and without an account:</p>
          <ol>
            <li>Install the ntfy app on your phone, from Google Play, F-Droid or the App Store.</li>
            <li>In the app, select the plus sign and subscribe to the topic below, typed exactly as shown.</li>
            <li>Save this, then use Send a test.</li>
          </ol>
        </>
      )}
      {kind === "telegram" && !channel && (
        <>
          <p>Alerts come from a Telegram bot of your own, which takes a minute to create:</p>
          <ol>
            <li>In Telegram, open a chat with @BotFather, send /newbot and answer its two questions. Copy the token it gives you.</li>
            <li>Open your new bot and send it any message. For a group, add the bot to the group and write something there.</li>
            <li>Paste the token below and select Find my chat.</li>
          </ol>
        </>
      )}
      {kind === "webhook" && !channel && (
        <p>
          Each alert is posted as JSON to an address you choose. That works with a Home Assistant webhook trigger, Gotify (https://your-gotify/message?token=…), a Slack or Mattermost incoming webhook, and anything else that takes a POST.
        </p>
      )}
      {discord && !channel && (
        <>
          <p>Alerts are posted to a Discord channel through a webhook, which you create in Discord:</p>
          <ol>
            <li>In Discord, hover over the channel you want the alerts in and select the cog, Edit Channel.</li>
            <li>Open Integrations, then Webhooks, and select New Webhook.</li>
            <li>Select the new webhook, then Copy Webhook URL, and paste it below.</li>
          </ol>
        </>
      )}
      <Field
        name={field("name")}
        label="Name"
        value={name}
        maxLength={60}
        autoComplete="off"
        onChange={(event) => setName(event.target.value)}
        hint={channel ? undefined : nameHints[kind]}
      />
      {kind === "ntfy" && (
        <>
          <Field
            name={field("topic")}
            label="Topic"
            value={topic}
            required={!channel || serverMoved}
            maxLength={64}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            onChange={(event) => setTopic(event.target.value)}
            hint={
              serverMoved
                ? "Enter the topic again, because the server changed."
                : channel
                  ? "Leave this empty to keep the saved topic and access token. IBRAMENU never shows them again."
                  : "Keep this hard to guess: on ntfy.sh, anyone who knows the topic can read your alerts. It's stored encrypted and never shown again, so subscribe to it now."
            }
          />
          <Field
            name={field("server")}
            label="ntfy server"
            type="url"
            value={server}
            required={false}
            autoComplete="off"
            spellCheck={false}
            placeholder="https://ntfy.sh"
            onChange={(event) => setServer(event.target.value)}
            hint="Change this only if you run your own ntfy server, such as http://192.168.1.20:8080."
          />
          <Field
            name={field("token")}
            label="Access token"
            type="password"
            value={token}
            required={false}
            autoComplete="off"
            onChange={(event) => setToken(event.target.value)}
            hint="Only if your ntfy server asks for one. It starts with tk_. Enter it together with the topic."
          />
        </>
      )}
      {kind === "telegram" && (
        <>
          <Field
            name={field("token")}
            label="Bot token"
            type="password"
            value={token}
            required={!channel}
            autoComplete="off"
            onChange={(event) => setToken(event.target.value)}
            hint={
              channel
                ? "Leave this empty to keep the saved token. IBRAMENU never shows it again."
                : "Treat it like a password: anyone who has it can control the bot. It's stored encrypted and never shown again."
            }
          />
          {token.trim() !== "" && (
            <div className="row">
              <button type="button" aria-disabled={finding} onClick={() => void findChats()}>
                {finding ? "Looking…" : "Find my chat"}
              </button>
            </div>
          )}
          {findProblem && (
            <p role="alert" className="bad">
              {findProblem}
            </p>
          )}
          {chats?.length === 0 && <p className="muted">No chat has written to this bot yet. Send the bot a message in Telegram, then select Find my chat again.</p>}
          {chats !== undefined && chats.length > 1 && (
            <div className="field" role="group" aria-label="Chats that wrote to this bot">
              {chats.map((found) => (
                <label key={found.id} className="choice">
                  <input type="radio" name={field("found")} checked={chat === found.id} onChange={() => setChat(found.id)} /> {found.name || "No name"}{" "}
                  <span className="muted">({found.id})</span>
                </label>
              ))}
            </div>
          )}
          <Field
            name={field("chat")}
            label="Chat ID"
            value={chat}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            onChange={(event) => setChat(event.target.value)}
            hint={
              foundOne && chat === foundOne.id
                ? `Found: ${foundOne.name || "a chat"}.`
                : "A number, filled in by Find my chat. A group's starts with a minus sign. A public channel can be written as @name."
            }
          />
        </>
      )}
      {kind === "webhook" && (
        <>
          <Field
            name={field("webhook")}
            label="Address"
            type="url"
            value={webhook}
            required={!channel}
            autoComplete="off"
            spellCheck={false}
            placeholder="https://…"
            onChange={(event) => setWebhook(event.target.value)}
            hint={
              channel
                ? "Leave this empty to keep the saved address. IBRAMENU never shows it again."
                : "It can hold a token, so IBRAMENU encrypts it and only ever shows the server's name. An address on your own network works too."
            }
          />
          <details className="more">
            <summary>What is sent</summary>
            <p>
              A POST with a JSON body: <code>title</code>, <code>message</code> (the details, one per line), <code>text</code> (title and details together), <code>lines</code> (the details as a list), <code>level</code> (problem, recovered or info), <code>kind</code> (what it is about, such as backup or linux), <code>priority</code> (8 for a problem, otherwise 4), <code>time</code> and <code>source</code>. Any answer from 200 to 299 counts as delivered. Redirects are not followed.
            </p>
          </details>
        </>
      )}
      {kind === "ntfy" || kind === "telegram" || kind === "webhook" ? null : discord ? (
        <Field
          name={field("webhook")}
          label="Webhook URL"
          type="url"
          value={webhook}
          required={!channel}
          autoComplete="off"
          spellCheck={false}
          placeholder="https://discord.com/api/webhooks/…"
          onChange={(event) => setWebhook(event.target.value)}
          hint={
            channel
              ? "Leave this empty to keep the saved webhook. IBRAMENU never shows it again."
              : "Treat it like a password: anyone who has it can post to that channel. IBRAMENU encrypts it and never shows it again."
          }
        />
      ) : (
        <>
          <Field
            name={field("host")}
            label="Mail server (SMTP)"
            value={email.host}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            onChange={(event) => set({ host: event.target.value })}
            hint={channel ? undefined : "Your email provider's outgoing mail server, such as smtp.gmail.com or smtp.office365.com."}
          />
          <div className="field">
            <label htmlFor={field("security")}>Encryption</label>
            <select
              id={field("security")}
              value={email.security}
              onChange={(event) => {
                const next = event.target.value as EmailSettings["security"];
                // The port follows, unless the person chose one of their own.
                const usual = (security: string) => securityWords.find(([value]) => value === security)?.[2];
                set({ security: next, port: email.port === usual(email.security) ? (usual(next) ?? email.port) : email.port });
              }}
            >
              {securityWords.map(([value, words]) => (
                <option key={value} value={value}>
                  {words}
                </option>
              ))}
            </select>
          </div>
          <Field
            name={field("port")}
            label="Port"
            type="number"
            className="short"
            min={1}
            max={65535}
            value={email.port || ""}
            onChange={(event) => set({ port: Number(event.target.value) })}
          />
          {email.security !== "none" && (
            <>
              <Field
                name={field("username")}
                label="User name"
                value={email.username}
                required={false}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                onChange={(event) => set({ username: event.target.value })}
                hint="Usually your full email address. Leave it empty if the mail server doesn't ask you to sign in."
              />
              {email.username.trim() !== "" && (
                <Field
                  name={field("password")}
                  label="Password"
                  type="password"
                  value={password}
                  required={!savedPassword}
                  autoComplete="new-password"
                  onChange={(event) => setPassword(event.target.value)}
                  hint={
                    savedPassword
                      ? "Leave this empty to keep the saved password."
                      : moved
                        ? "Enter the password again, because the mail server or the user name changed."
                        : "Gmail, Outlook, iCloud and most providers need an app password, created in your account's security settings. Your normal password won't work. It's stored encrypted and never shown again."
                  }
                />
              )}
            </>
          )}
          <Field
            name={field("from")}
            label="Send from"
            type="email"
            value={email.from}
            autoComplete="off"
            onChange={(event) => set({ from: event.target.value })}
            hint="The address the alerts come from. Most providers only accept your own address."
          />
          <Field
            name={field("to")}
            label="Send to"
            value={to}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            onChange={(event) => setTo(event.target.value)}
            hint="One or more addresses, separated by commas."
          />
        </>
      )}
      <div className="field" role="group" aria-labelledby={field("events")}>
        <label id={field("events")}>Alert me when</label>
        {eventNames.map((event) => (
          <label key={event} className="choice">
            <input
              type="checkbox"
              checked={events.includes(event)}
              onChange={(change) => setEvents(eventNames.filter((other) => (other === event ? change.target.checked : events.includes(other))))}
            />{" "}
            {eventWords[event][0]} <span className="muted">({eventWords[event][2]})</span>
          </label>
        ))}
      </div>
      <label>
        <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} /> On: send alerts here
      </label>
      <p className="muted">
        Alerts name your servers and say what&apos;s wrong with them.{" "}
        {privacy[kind]}{" "}
        After saving, use Send a test to check that it works.
      </p>
    </Form>
  );
}
