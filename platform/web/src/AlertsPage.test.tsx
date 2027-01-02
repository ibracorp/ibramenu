import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { addresses, deliveryText, eventsText, newTopic, placeText, summaryText } from "./AlertsPage";
import type { AlertChannel, Alerts } from "./api";

afterEach(() => {
  cleanup();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
});

/** Lets the server give these answers, in this order. */
function serverAnswers(...answers: [code: number, body: object][]) {
  const fetch = vi.fn(async (_path: string, _options?: RequestInit) => {
    const next = answers.shift();
    if (!next) throw new TypeError("no connection");
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const sent = (fetch: ReturnType<typeof serverAnswers>, call: number) => {
  const [path, options] = fetch.mock.calls[call] ?? [];
  return [options?.method, path, options?.body ? JSON.parse(String(options.body)) : undefined];
};
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };

const homelab: AlertChannel = { id: 1, name: "Homelab", kind: "discord", enabled: true, events: ["backup", "linux"] };
const mail: AlertChannel = {
  id: 2,
  name: "My email",
  kind: "email",
  enabled: true,
  events: ["check"],
  email: { host: "smtp.example.com", port: 587, security: "starttls", username: "ada@example.com", from: "ada@example.com", to: ["ada@example.com"] },
  last: { channel: "My email", state: "failed", detail: "The mail server refused the user name or password.", at: 1798389000 },
};
const settings = { address: "", summaryDay: 1, summaryTime: "08:00", zone: "" };
const empty: Alerts = { channels: [], alerts: [], settings };

test("adds a Discord channel, with the steps to get a webhook", async () => {
  window.history.pushState(null, "", "/alerts");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, empty],
    [422, { error: "That isn't a Discord webhook URL. It starts with https://discord.com/api/webhooks/" }],
    [200, homelab],
    [200, { channels: [homelab], alerts: [], settings }],
  );
  render(<App />);
  expect(await screen.findByText(/Nowhere yet, so no alerts are sent/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Alerts" }).getAttribute("aria-current")).toBe("page");

  press("Add a place");
  fireEvent.click(screen.getByRole("menuitem", { name: "Discord channel" }));
  expect(screen.getByText(/Open Integrations, then Webhooks, and select New Webhook/)).toBeTruthy();
  type("Name", "Homelab");
  type("Webhook URL", " https://example.com/hook ");
  // Everything is ticked to begin with.
  fireEvent.click(screen.getByLabelText(/A scheduled check finds a problem/));
  fireEvent.click(screen.getByLabelText(/A patch window or workflow has a problem/));
  fireEvent.click(screen.getByLabelText(/A Proxmox server or node stops responding/));
  for (const newer of [/A Proxmox guest stops by itself/, /A disk is nearly full/, /An app stops working/, /HTTPS certificate is about to run out/, /Someone may be guessing a password/, /A new IBRAMENU version is out/, /The weekly summary/]) {
    fireEvent.click(screen.getByLabelText(newer));
  }
  press("Add Discord channel");
  expect((await screen.findByRole("alert")).textContent).toContain("That isn't a Discord webhook URL");
  expect(sent(fetch, 2)).toEqual([
    "POST",
    "/api/v1/alerts/channels",
    { name: "Homelab", kind: "discord", enabled: true, events: ["backup", "linux"], webhook: "https://example.com/hook", zone: expect.any(String) },
  ]);

  type("Webhook URL", "https://discord.com/api/webhooks/1/abc");
  press("Add Discord channel");
  expect(await screen.findByText("Posts to a Discord channel about failed backups and Linux servers that stop responding.")).toBeTruthy();
  // The form closes, and the webhook is not on the page any more.
  expect(screen.queryByLabelText("Webhook URL")).toBeNull();
  expect(document.body.textContent).not.toContain("webhooks/1/abc");
});

test("adds email, and the port follows the encryption", async () => {
  window.history.pushState(null, "", "/alerts");
  const fetch = serverAnswers([200, signedIn], [200, empty], [200, mail], [200, { channels: [mail], alerts: [], settings }]);
  render(<App />);
  await screen.findByText(/Nowhere yet/);
  press("Add a place");
  fireEvent.click(screen.getByRole("menuitem", { name: "Email" }));
  expect((screen.getByLabelText("Port") as HTMLInputElement).value).toBe("587");
  // No password is asked for until there is a user name.
  expect(screen.queryByLabelText("Password")).toBeNull();
  fireEvent.change(screen.getByLabelText("Encryption"), { target: { value: "tls" } });
  expect((screen.getByLabelText("Port") as HTMLInputElement).value).toBe("465");
  // Without encryption nobody signs in.
  fireEvent.change(screen.getByLabelText("Encryption"), { target: { value: "none" } });
  expect((screen.getByLabelText("Port") as HTMLInputElement).value).toBe("25");
  expect(screen.queryByLabelText("User name")).toBeNull();
  fireEvent.change(screen.getByLabelText("Encryption"), { target: { value: "starttls" } });

  type("Name", "My email");
  type("Mail server (SMTP)", "smtp.example.com");
  type("User name", "ada@example.com");
  expect(screen.getByText(/most providers need an app password/)).toBeTruthy();
  type("Password", "app password");
  type("Send from", "ada@example.com");
  type("Send to", "ada@example.com, grace@example.com\n");
  press("Add email");
  expect(await screen.findByText(/Emails ada@example.com through smtp.example.com, port 587/)).toBeTruthy();
  expect(sent(fetch, 2)).toEqual([
    "POST",
    "/api/v1/alerts/channels",
    {
      name: "My email",
      kind: "email",
      enabled: true,
      events: ["backup", "linux", "proxmox", "guest", "disk", "check", "patch", "app", "certificate", "signin", "version", "summary"],
      zone: expect.any(String),
      email: {
        host: "smtp.example.com",
        port: 587,
        security: "starttls",
        username: "ada@example.com",
        from: "ada@example.com",
        to: ["ada@example.com", "grace@example.com"],
      },
      password: "app password",
    },
  ]);
  expect(screen.getByText(/Last alert, .*: Not sent. The mail server refused the user name or password./)).toBeTruthy();
});

test("sends a test, changes a channel without its secret, turns it off and removes it", async () => {
  window.history.pushState(null, "", "/alerts");
  const both: Alerts = {
    channels: [homelab, mail],
    alerts: [
      {
        id: 9,
        at: 1798389000,
        kind: "linux",
        level: "problem",
        title: "web-01 isn't responding",
        lines: ["Its agent hasn't connected to IBRAMENU for about 6 minutes."],
        deliveries: [
          { channel: "Homelab", state: "sent" },
          { channel: "Pager", state: "pending", detail: "Discord refused the message (HTTP 500)." },
        ],
      },
    ],
     settings: { address: "https://ibramenu.example.com", summaryDay: 0, summaryTime: "18:30", zone: "Australia/Sydney" },
  };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, both],
    [502, { error: "The mail server refused the user name or password." }],
    [200, {}],
    [200, both],
    [200, mail],
    [200, both],
    [200, homelab],
    [200, both],
    [200, {}],
    [200, { channels: [mail], alerts: both.alerts }],
  );
  render(<App />);
  const row = within(within(await screen.findByRole("list", { name: "Recent alerts" })).getByText("web-01 isn't responding").closest("li")!);
  expect(row.getByText("Homelab: Sent")).toBeTruthy();
  expect(row.getByText("Pager: Not sent yet. IBRAMENU keeps trying for a day. Discord refused the message (HTTP 500).")).toBeTruthy();

  // A test that fails says why, and one that works says where to look.
  press("Send a test to My email");
  expect((await screen.findByRole("alert")).textContent).toBe("The mail server refused the user name or password.");
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/alerts/channels/2/test", {}]);
  press("Send a test to Homelab");
  expect(await screen.findByText("Test sent. Check the Discord channel.")).toBeTruthy();

  // A change keeps the saved password, unless the mail server changes.
  press("Change My email");
  expect((screen.getByLabelText("Password") as HTMLInputElement).required).toBe(false);
  expect(screen.getByText("Leave this empty to keep the saved password.")).toBeTruthy();
  type("Mail server (SMTP)", "mail.example.org");
  expect((screen.getByLabelText("Password") as HTMLInputElement).required).toBe(true);
  expect(screen.getByText("Enter the password again, because the mail server or the user name changed.")).toBeTruthy();
  type("Mail server (SMTP)", "smtp.example.com");
  type("Send to", "grace@example.com");
  press("Save changes");
  await screen.findByText("Test sent. Check the Discord channel.");
  await vi.waitFor(() => expect(screen.queryByLabelText("Send to")).toBeNull());
  expect(sent(fetch, 5)).toEqual([
    "PUT",
    "/api/v1/alerts/channels/2",
    { name: "My email", kind: "email", enabled: true, events: ["check"], email: { ...mail.email, to: ["grace@example.com"] } },
  ]);

  press("Turn off Homelab");
  await vi.waitFor(() => expect(fetch.mock.calls.length).toBe(9));
  expect(sent(fetch, 7)).toEqual(["PUT", "/api/v1/alerts/channels/1", { name: "Homelab", kind: "discord", enabled: false, events: ["backup", "linux"] }]);

  press("Remove Homelab");
  expect(screen.getByRole("group", { name: "Remove Homelab?" }).textContent).toContain("Remove Homelab? No more alerts are sent there");
  press("Yes, remove");
  await vi.waitFor(() => expect(screen.queryByText("Homelab", { selector: "strong" })).toBeNull());
  expect(sent(fetch, 9)).toEqual(["DELETE", "/api/v1/alerts/channels/1", undefined]);
});

test("says things in words", () => {
  expect(eventsText(["patch", "backup"])).toBe("failed backups and patch windows and workflows with a problem");
  expect(eventsText(["check"])).toBe("scheduled checks that find a problem");
  expect(eventsText(["proxmox", "linux", "backup"])).toBe(
    "failed backups, Linux servers that stop responding and Proxmox servers and nodes that stop responding",
  );
  expect(deliveryText({ channel: "x", state: "pending" })).toBe("Sending…");
  expect(deliveryText({ channel: "x", state: "failed" })).toBe("Not sent");
  expect(addresses(" a@b.c,d@e.f ;\n g@h.i ")).toEqual(["a@b.c", "d@e.f", "g@h.i"]);
});

const choose = (name: string) => {
  press("Add a place");
  fireEvent.click(screen.getByRole("menuitem", { name }));
};

test("adds a phone through ntfy, with a topic that nobody guesses", async () => {
  window.history.pushState(null, "", "/alerts");
  const phone: AlertChannel = { id: 3, name: "My phone", kind: "ntfy", enabled: true, events: ["backup"], ntfy: { server: "https://ntfy.sh" } };
  const fetch = serverAnswers([200, signedIn], [200, empty], [200, phone], [200, { channels: [phone], alerts: [], settings }], [200, {}], [200, { channels: [phone], alerts: [], settings }]);
  render(<App />);
  await screen.findByText(/Nowhere yet, so no alerts are sent/);
  await act(async () => {});
  choose("Phone notification (ntfy)");
  expect(screen.getByText(/Install the ntfy app on your phone/)).toBeTruthy();
  const topic = (screen.getByLabelText("Topic") as HTMLInputElement).value;
  expect(topic).toMatch(/^ibramenu-[a-z2-9]{12}$/);
  expect(newTopic()).not.toBe(topic);
  type("Name", "My phone");
  for (const other of [
    "A Linux server stops responding",
    "A Proxmox server or node stops responding",
    "A Proxmox guest stops by itself",
    "A disk is nearly full",
    "A scheduled check finds a problem",
    "A patch window or workflow has a problem",
    "An app stops working",
    "IBRAMENU's HTTPS certificate is about to run out",
    "Someone may be guessing a password",
    "A new IBRAMENU version is out",
    "The weekly summary",
  ]) {
    fireEvent.click(screen.getByLabelText(new RegExp(`^${other}`)));
  }
  press("Add ntfy");
  expect(await screen.findByText("Sends notifications through ntfy.sh about failed backups.")).toBeTruthy();
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/alerts/channels", { name: "My phone", kind: "ntfy", enabled: true, events: ["backup"], ntfy: { server: "https://ntfy.sh" }, topic, zone: expect.any(String) }]);
  // The form is gone, and the topic with it.
  expect(screen.queryByLabelText("Topic")).toBeNull();
  press("Send a test to My phone");
  expect(await screen.findByText("Test sent. Check your phone.")).toBeTruthy();
});

test("adds a Telegram bot and finds the chat for it", async () => {
  window.history.pushState(null, "", "/alerts");
  const bot: AlertChannel = { id: 4, name: "Telegram", kind: "telegram", enabled: true, events: ["backup", "linux", "proxmox", "guest", "disk", "check", "patch", "app", "certificate", "signin", "version", "summary"], telegram: { chat: "4242" } };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, empty],
    [502, { error: "Telegram doesn't know this bot token. Copy it again from @BotFather." }],
    [200, { chats: [] }],
    [200, { chats: [{ id: "4242", name: "Ada L" }] }],
    [200, bot],
    [200, { channels: [bot], alerts: [], settings }],
  );
  render(<App />);
  await screen.findByText(/Nowhere yet, so no alerts are sent/);
  await act(async () => {});
  choose("Telegram");
  expect(screen.getByText(/open a chat with @BotFather, send \/newbot/)).toBeTruthy();
  // Nothing to look up before there is a token.
  expect(screen.queryByRole("button", { name: "Find my chat" })).toBeNull();
  type("Name", "Telegram");
  type("Bot token", " 123:abc ");
  press("Find my chat");
  expect((await screen.findByRole("alert")).textContent).toContain("Telegram doesn't know this bot token");
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/alerts/telegram-chats", { token: "123:abc" }]);
  press("Find my chat");
  expect(await screen.findByText(/No chat has written to this bot yet/)).toBeTruthy();
  press("Find my chat");
  expect(await screen.findByText("Found: Ada L.")).toBeTruthy();
  expect((screen.getByLabelText("Chat ID") as HTMLInputElement).value).toBe("4242");
  press("Add Telegram");
  expect(await screen.findByText("Messages Telegram chat 4242 about everything.")).toBeTruthy();
  expect(sent(fetch, 5)[2]).toMatchObject({ kind: "telegram", telegram: { chat: "4242" }, token: "123:abc" });
});

test("adds a webhook and says what is sent to it", async () => {
  window.history.pushState(null, "", "/alerts");
  const hook: AlertChannel = { id: 5, name: "Home Assistant", kind: "webhook", enabled: true, events: ["linux"], webhook: { host: "ha.example.com:8123" } };
  const fetch = serverAnswers([200, signedIn], [200, empty], [200, hook], [200, { channels: [hook], alerts: [], settings }], [200, hook], [200, { channels: [{ ...hook, enabled: false }], alerts: [], settings }]);
  render(<App />);
  await screen.findByText(/Nowhere yet, so no alerts are sent/);
  await act(async () => {});
  choose("Webhook (Home Assistant, Gotify, Slack)");
  expect(screen.getByText("What is sent")).toBeTruthy();
  type("Name", "Home Assistant");
  type("Address", "http://ha.example.com:8123/api/webhook/secret-id");
  press("Add webhook");
  expect(await screen.findByText(/^Posts to a webhook at ha.example.com:8123 about/)).toBeTruthy();
  expect(sent(fetch, 2)[2]).toMatchObject({ kind: "webhook", webhook: "http://ha.example.com:8123/api/webhook/secret-id" });
  // Turning it off sends nothing secret, because the page never had it.
  press("Turn off Home Assistant");
  await screen.findByText("Off. Nothing is sent here until you turn it on.");
  expect(sent(fetch, 4)).toEqual(["PUT", "/api/v1/alerts/channels/5", { name: "Home Assistant", kind: "webhook", enabled: false, events: ["linux"] }]);
});

test("the form of a new place can be closed again", async () => {
  window.history.pushState(null, "", "/alerts");
  serverAnswers([200, signedIn], [200, empty]);
  render(<App />);
  await screen.findByText(/Nowhere yet, so no alerts are sent/);
  await act(async () => {});
  choose("Telegram");
  press("Cancel");
  expect(screen.queryByLabelText("Bot token")).toBeNull();
});

test("says where each kind of place sends to", () => {
  const base = { id: 1, name: "x", enabled: true, events: [] as AlertChannel["events"] };
  expect(placeText({ ...base, kind: "ntfy", ntfy: { server: "http://192.168.1.20:8080" } })).toBe("Sends notifications through 192.168.1.20:8080");
  expect(placeText({ ...base, kind: "webhook" })).toBe("Posts to a webhook");
  expect(placeText({ ...base, kind: "discord" })).toBe("Posts to a Discord channel");
});

test("shows where alerts link to and when the summary goes out, and changes both", async () => {
  window.history.pushState(null, "", "/alerts");
  const saved = { address: "https://ibramenu.example.com", summaryDay: 5, summaryTime: "18:30", zone: "Australia/Sydney" };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, empty],
    [422, { error: "No place gets the weekly summary yet. Tick “The weekly summary” for one of them first." }],
    [200, saved],
    [200, { ...empty, settings: saved }],
  );
  render(<App />);
  expect(await screen.findByText(/Alerts carry no link back to IBRAMENU yet. The weekly summary goes out on Monday at 08:00 \(UTC\)/)).toBeTruthy();
  await act(async () => {});
  press("Change");
  // The address this browser has IBRAMENU open at is offered.
  expect((screen.getByLabelText("Address of IBRAMENU") as HTMLInputElement).value).toBe(window.location.origin);
  press("Send a summary now");
  expect((await screen.findByRole("alert")).textContent).toContain("No place gets the weekly summary yet");
  type("Address of IBRAMENU", " https://ibramenu.example.com ");
  fireEvent.change(screen.getByLabelText("Weekly summary on"), { target: { value: "5" } });
  type("At", "18:30");
  press("Save");
  expect(await screen.findByText("https://ibramenu.example.com")).toBeTruthy();
  expect(screen.getByText(/The weekly summary goes out on Friday at 18:30 \(Australia\/Sydney\)/)).toBeTruthy();
  expect(sent(fetch, 3)).toEqual(["PUT", "/api/v1/alerts/settings", { address: "https://ibramenu.example.com", summaryDay: 5, summaryTime: "18:30", zone: expect.any(String) }]);
  expect(screen.queryByLabelText("Address of IBRAMENU")).toBeNull();
});

test("a saved time zone stays unless the person picks this browser's", async () => {
  window.history.pushState(null, "", "/alerts");
  const saved = { address: "", summaryDay: 1, summaryTime: "08:00", zone: "Pacific/Chatham" };
  const fetch = serverAnswers([200, signedIn], [200, { ...empty, settings: saved }], [200, saved], [200, { ...empty, settings: saved }]);
  render(<App />);
  await screen.findByText(/Monday at 08:00 \(Pacific\/Chatham\)/);
  await act(async () => {});
  press("Change");
  expect((screen.getByLabelText("Time zone") as HTMLSelectElement).value).toBe("Pacific/Chatham");
  type("Address of IBRAMENU", "");
  press("Save");
  await act(async () => {});
  expect(sent(fetch, 2)).toEqual(["PUT", "/api/v1/alerts/settings", { address: "", summaryDay: 1, summaryTime: "08:00", zone: "Pacific/Chatham" }]);
});

test("a notice is not shown as a problem", async () => {
  window.history.pushState(null, "", "/alerts");
  serverAnswers(
    [200, signedIn],
    [200, { ...empty, alerts: [{ id: 1, at: 1798389000, kind: "summary", level: "info", title: "Weekly summary: everything looks fine", lines: [], deliveries: [] }] }],
  );
  render(<App />);
  expect((await screen.findByText("Weekly summary: everything looks fine")).className).toBe("");
  expect(summaryText({ address: "", summaryDay: 0, summaryTime: "07:05", zone: "Europe/London" })).toBe("Sunday at 07:05 (Europe/London)");
});
