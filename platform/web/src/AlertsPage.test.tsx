import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { addresses, deliveryText, eventsText } from "./AlertsPage";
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
const empty: Alerts = { channels: [], alerts: [] };

test("adds a Discord channel, with the steps to get a webhook", async () => {
  window.history.pushState(null, "", "/alerts");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, empty],
    [422, { error: "That isn't a Discord webhook URL. It starts with https://discord.com/api/webhooks/" }],
    [200, homelab],
    [200, { channels: [homelab], alerts: [] }],
  );
  render(<App />);
  expect(await screen.findByText(/Nowhere yet, so no alerts are sent/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Alerts" }).getAttribute("aria-current")).toBe("page");

  press("Add a Discord channel");
  expect(screen.getByText(/Open Integrations, then Webhooks, and select New Webhook/)).toBeTruthy();
  type("Name", "Homelab");
  type("Webhook URL", " https://example.com/hook ");
  // Everything is ticked to begin with.
  fireEvent.click(screen.getByLabelText(/A scheduled check finds a problem/));
  fireEvent.click(screen.getByLabelText(/A patch window or workflow has a problem/));
  fireEvent.click(screen.getByLabelText(/A Proxmox server or node stops responding/));
  press("Add Discord channel");
  expect((await screen.findByRole("alert")).textContent).toContain("That isn't a Discord webhook URL");
  expect(sent(fetch, 2)).toEqual([
    "POST",
    "/api/v1/alerts/channels",
    { name: "Homelab", kind: "discord", enabled: true, events: ["backup", "linux"], webhook: "https://example.com/hook" },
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
  const fetch = serverAnswers([200, signedIn], [200, empty], [200, mail], [200, { channels: [mail], alerts: [] }]);
  render(<App />);
  await screen.findByText(/Nowhere yet/);
  press("Add an email address");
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
  expect(screen.getByText(/most other providers need an app password/)).toBeTruthy();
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
      events: ["backup", "linux", "proxmox", "check", "patch"],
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
  expect(row.getByText("Pager: Not sent yet, trying again soon. Discord refused the message (HTTP 500).")).toBeTruthy();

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
  expect(screen.getByText(/Remove Homelab\? No more alerts are sent there/)).toBeTruthy();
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
