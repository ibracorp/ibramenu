import { useCallback, useEffect, useState } from "react";
import { useCan } from "./Role";
import {
  listAlerts,
  removeAlertChannel,
  saveAlertChannel,
  testAlertChannel,
  type Alert,
  type AlertChannel,
  type AlertChannelRequest,
  type AlertDelivery,
  type AlertEvent,
  type Alerts,
  type EmailSettings,
} from "./api";
import { Field, Form } from "./Form";
import { formatTime } from "./format";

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
  check: [
    "A scheduled check finds a problem",
    "scheduled checks that find a problem",
    "low disk space, failed services, security updates and more, from the checks you set up on the Maintenance page",
  ],
  patch: ["A patch window or workflow has a problem", "patch windows and workflows with a problem", "it failed, was missed, or left a server that needs a reboot"],
};
const eventNames = Object.keys(eventWords) as AlertEvent[];

const securityWords: [value: EmailSettings["security"], words: string, port: number][] = [
  ["starttls", "STARTTLS (usually port 587)", 587],
  ["tls", "TLS (usually port 465)", 465],
  ["none", "None (a relay on your own network, usually port 25)", 25],
];

/** Says what a channel is told about, such as "failed backups and Linux servers that stop responding". */
export function eventsText(events: AlertEvent[]): string {
  const words = eventNames.filter((name) => events.includes(name)).map((name) => eventWords[name][1]);
  return words.length < 2 ? (words[0] ?? "") : `${words.slice(0, -1).join(", ")} and ${words.at(-1)}`;
}

/** Says how an alert went to one channel. */
export function deliveryText(delivery: AlertDelivery): string {
  if (delivery.state === "sent") return "Sent";
  if (delivery.state === "pending") return delivery.detail ? `Not sent yet, trying again soon. ${delivery.detail}` : "Sending…";
  return delivery.detail ? `Not sent. ${delivery.detail}` : "Not sent";
}

const deliveryClass = (delivery: AlertDelivery) => (delivery.state === "sent" ? "good" : delivery.state === "pending" ? "muted" : "bad");

/** Reads the addresses that a person typed, separated by commas, spaces or lines. */
export const addresses = (typed: string) => typed.split(/[\s,;]+/).filter(Boolean);

export function AlertsPage() {
  const can = useCan();
  const [data, setData] = useState<Alerts>();
  const [problem, setProblem] = useState("");
  const [adding, setAdding] = useState<AlertChannel["kind"]>();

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
        IBRAMENU can tell you on Discord or by email when something needs attention: a backup that failed, a server that stopped responding, or a scheduled check that found a problem. Each alert is sent once, and you&apos;re told again when a server is back.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {data ? `This may be out of date. ${problem}` : problem}
        </p>
      )}
      {!data && !problem && <p role="status">Loading…</p>}
      {data && (
        <>
          <div className="row section-head">
            <h2>Where alerts are sent</h2>
            {can.admin && (
              <div className="row">
                {(["discord", "email"] as const).map((kind) => (
                  <button key={kind} type="button" aria-expanded={adding === kind} onClick={() => setAdding(adding === kind ? undefined : kind)}>
                    {kind === "discord" ? "Add a Discord channel" : "Add an email address"}
                  </button>
                ))}
              </div>
            )}
          </div>
          {adding && (
            <ChannelForm
              key={adding}
              kind={adding}
              onSaved={async () => {
                setAdding(undefined);
                await load();
              }}
            />
          )}
          {data.channels.length === 0 ? (
            <p className="empty">
              Nowhere yet, so no alerts are sent. {can.admin ? "Add a Discord channel or an email address with the buttons above." : "An administrator can add a Discord channel or an email address."}
            </p>
          ) : (
            <ul className="cards pair">
              {data.channels.map((channel) => (
                <ChannelCard key={channel.id} channel={channel} onChanged={load} />
              ))}
            </ul>
          )}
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
        <strong className={alert.level === "recovered" ? "good" : "bad"}>{alert.title}</strong>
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
  });

  return (
    <li>
      <div className="row">
        <strong>{channel.name}</strong>
        <span className="note">{channel.kind === "discord" ? "Discord" : "Email"}</span>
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
        {email ? `Emails ${email.to.join(", ")} through ${email.host}, port ${email.port}` : "Posts to a Discord channel"} about {eventsText(channel.events)}.
      </p>
      {channel.enabled ? <p className="good">On.</p> : <p className="muted">Off. Nothing is sent here until you turn it on.</p>}
      {channel.last && (
        <p className={deliveryClass(channel.last)}>
          Last alert, {formatTime(channel.last.at ?? 0)}: {deliveryText(channel.last)}
        </p>
      )}
      {tested && (
        <p role="status" className="good">
          Test sent. {email ? "Check the inbox, and the spam folder if it isn't there." : "Check the Discord channel."}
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
  kind: AlertChannel["kind"];
  /** The channel to change. Left out: a new one. */
  channel?: AlertChannel;
  onSaved: () => Promise<void>;
}

function ChannelForm({ kind, channel, onSaved }: FormProps) {
  const discord = kind === "discord";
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
    await saveAlertChannel(
      discord
        ? { name, kind, enabled, events, webhook: webhook.trim() || undefined }
        : {
            name,
            kind,
            enabled,
            events,
            // Nobody signs in over a connection that isn't encrypted.
            email: { ...email, username: email.security === "none" ? "" : email.username.trim(), to: addresses(to) },
            password: password || undefined,
          },
      channel?.id,
    );
    await onSaved();
  }

  return (
    <Form button={channel ? "Save changes" : discord ? "Add Discord channel" : "Add email"} onSend={send}>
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
        hint={channel ? undefined : discord ? "Such as “Homelab Discord”." : "Such as “My email”."}
      />
      {discord ? (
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
        {discord
          ? "They pass through Discord, and everyone who can read the channel sees them."
          : "They travel like any other email, so send them to an inbox you trust."}{" "}
        After saving, use Send a test to check that it works.
      </p>
    </Form>
  );
}
