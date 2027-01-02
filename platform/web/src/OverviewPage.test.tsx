import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import type { Overview } from "./api";

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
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

const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };

const overview: Overview = {
  at: 1798430000,
  linux: [
    { id: 1, name: "web", os: "Debian GNU/Linux 12 (bookworm)", connected: true, lastSeen: 1798430000, level: "ok", disk: 0.4, updates: 0, security: 0, failedServices: 0, containers: 4, troubled: 0, issues: [] },
    {
      id: 2,
      name: "media",
      connected: true,
      lastSeen: 1798430000,
      level: "attention",
      disk: 0.95,
      rebootRequired: true,
      updates: 7,
      security: 2,
      failedServices: 1,
      containers: 12,
      troubled: 1,
      issues: [
        { level: "attention", area: "health", text: "Its disk is 95% full, with 5.0 GB free." },
        { level: "attention", area: "updates", text: "7 updates are pending, 2 of them security updates." },
        { level: "attention", area: "health", text: "It needs a reboot to finish earlier updates.", fix: "reboot" },
      ],
    },
    { id: 3, name: "dns", connected: false, lastSeen: 0, level: "attention", issues: [{ level: "attention", area: "health", text: "Its agent has never connected." }] },
    { id: 4, name: "backup", connected: true, lastSeen: 1798430000, level: "info", updates: 3, security: 0, issues: [{ level: "info", area: "updates", text: "3 updates are pending. None are security updates." }] },
  ],
  proxmox: [
    {
      id: 1,
      name: "pve.example.com:8006",
      reachable: true,
      version: "8.4.1",
      level: "attention",
      nodes: 2,
      nodesOnline: 2,
      guests: 9,
      guestsRunning: 7,
      backupsKnown: true,
      backupJobs: 1,
      nextBackup: 1798470000,
      unprotected: 2,
      lastBackup: 1798400000,
      failedBackups: 1,
      updates: 5,
      updateNotes: [],
      issues: [
        { level: "attention", area: "backups", text: "No backup job covers 2 guests: db (101), test (105)." },
        { level: "info", area: "updates", text: "5 updates are pending on node pve1. Install them from that node's Updates page in Proxmox." },
      ],
    },
  ],
  lastCheck: { runId: 7, name: "Morning check", finishedAt: 1798420000, attention: 3 },
};

test("shows health, pending updates and backups at a glance", async () => {
  const fetch = serverAnswers([200, signedIn], [200, overview], [200, { connections: [] }]);
  render(<App />);
  expect(await screen.findByRole("button", { name: "Refresh" })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "Home" })).toBeTruthy();
  expect(fetch.mock.calls[1]?.[0]).toBe("/api/v1/overview");
  expect(screen.getByRole("link", { name: "Home" }).getAttribute("aria-current")).toBe("page");

  // The numbers: three of five servers need a look, four are online.
  const tile = (name: string) => screen.getByText(name, { selector: "dt" }).nextElementSibling?.textContent?.replace(/\s+/g, " ").trim();
  expect(tile("Need attention")).toBe("3 of 5 servers");
  expect(tile("Online")).toBe("4 of 5");
  expect(tile("Pending updates")).toBe("15 2 security");
  expect(tile("Guests without a backup job")).toBe("2");
  expect(tile("Failed backups")).toBe("1");

  // What needs attention, with the server each line is about. Notes are not listed.
  const attention = within(screen.getByRole("region", { name: "Needs attention" }));
  expect(attention.getAllByRole("listitem").map((item) => item.textContent)).toEqual([
    "pve.example.com:8006: No backup job covers 2 guests: db (101), test (105).",
    "dns: Its agent has never connected.",
    "media: Its disk is 95% full, with 5.0 GB free.",
    "media: 7 updates are pending, 2 of them security updates.",
    "media: It needs a reboot to finish earlier updates. Reboot",
  ]);
  // The reboot is one press away: the link opens the question on the server's tile.
  expect(attention.getByRole("link", { name: "Reboot media" }).getAttribute("href")).toBe("/linux/2/reboot");
  expect(attention.getByText(/Last scheduled check: Morning check, .* It found 3 things that need attention\./)).toBeTruthy();

  // The servers that need a look come first.
  const linux = within(screen.getByRole("region", { name: "Linux servers" }));
  expect(linux.getAllByRole("rowheader").map((cell) => cell.textContent)).toEqual(["dns", "media", "backup", "webDebian GNU/Linux 12 (bookworm)"]);
  const media = within(linux.getByRole("rowheader", { name: "media" }).closest("tr")!);
  expect(media.getAllByRole("cell").map((cell) => cell.textContent)).toEqual(["3 issues", "7 2 security", "95%", "Needed", "1", "12 1 unhealthy"]);
  expect(linux.getByText("Never connected.")).toBeTruthy();

  // Only the ones that need attention, or one by name.
  fireEvent.click(linux.getByRole("button", { name: "Needs attention (2)" }));
  expect(linux.getAllByRole("rowheader").map((cell) => cell.textContent)).toEqual(["dns", "media"]);
  fireEvent.change(linux.getByLabelText("Find a server"), { target: { value: "WEB" } });
  expect(linux.getByText("No server matches that name.")).toBeTruthy();
  fireEvent.click(linux.getByRole("button", { name: "All (4)" }));
  expect(linux.getAllByRole("rowheader")).toHaveLength(1);

  const proxmox = within(screen.getByRole("region", { name: "Proxmox and backups" }));
  expect(proxmox.getAllByRole("cell").map((cell) => cell.textContent).slice(0, 5)).toEqual(["1 issue", "2 of 2", "7 of 9", "5", "1"]);
  expect(proxmox.getByText("2 guests")).toBeTruthy();

  // A server's name leads to its page.
  fireEvent.click(proxmox.getByRole("link", { name: "pve.example.com:8006" }));
  expect(window.location.pathname).toBe("/proxmox/1");
  expect(await screen.findByRole("heading", { name: "Proxmox servers" })).toBeTruthy();
});

test("says that a Proxmox node's updates can't be seen, instead of showing none", async () => {
  const note =
    "Can't see pending updates on node pve1. Proxmox VE older than 9.2.31 doesn't show them to a read-only account. Update Proxmox on that node, and they'll show here.";
  const pve = { ...overview.proxmox[0]!, level: "info" as const, updates: undefined, updateNotes: [note], issues: [{ level: "info" as const, area: "updates" as const, text: note }] };
  serverAnswers([200, signedIn], [200, { at: 1798430000, linux: [], proxmox: [pve] }]);
  render(<App />);
  const proxmox = within(await screen.findByRole("region", { name: "Proxmox and backups" }));
  expect(proxmox.getAllByRole("cell").map((cell) => cell.textContent)[3]).toBe("Can't see");
  expect(proxmox.getByText(note)).toBeTruthy();
  // Nothing is known, so no number is shown for it either.
  expect(screen.queryByText("Pending updates", { selector: "dt" })).toBeNull();
  cleanup();
  window.history.replaceState(null, "", "/");

  // Two nodes, one of them hidden: the number of the other, and the same warning.
  serverAnswers([200, signedIn], [200, { at: 1798430000, linux: [], proxmox: [{ ...pve, updates: 0 }] }]);
  render(<App />);
  const again = within(await screen.findByRole("region", { name: "Proxmox and backups" }));
  expect(again.getAllByRole("cell").map((cell) => cell.textContent)[3]).toBe("None Partial");
});

test("says so when everything is fine", async () => {
  serverAnswers([200, signedIn], [200, { at: 1798430000, linux: [overview.linux[0]], proxmox: [] }]);
  render(<App />);
  expect(await screen.findByText("Everything looks good. No server needs attention right now.")).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Proxmox and backups" })).toBeNull();
  expect(screen.queryByText("Failed backups")).toBeNull();
});

test("welcomes a new install, and refreshes when asked", async () => {
  const fetch = serverAnswers([200, signedIn], [200, { at: 1798430000, linux: [], proxmox: [] }]);
  render(<App />);
  expect(await screen.findByText("Welcome to IBRAMENU.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "connecting a Proxmox server" }).getAttribute("href")).toBe("/proxmox");
  expect(screen.getByRole("link", { name: "adding a Linux server" }).getAttribute("href")).toBe("/linux");
  expect(fetch).toHaveBeenCalledTimes(2);
});

test("keeps the last reading when a refresh fails", async () => {
  const fetch = serverAnswers([200, signedIn], [200, overview], [502, { error: "Can't reach the servers." }]);
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Refresh" }));
  expect((await screen.findByRole("alert")).textContent).toBe("Can't reach the servers.");
  expect(screen.getByRole("rowheader", { name: "media" })).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(3);
});

test("says what was ended after IBRAMENU was off for long, or a backup was restored", async () => {
  const at = 1_800_298_800;
  const ended = ["the workflow Safe update night", "a patch run (started by ada)"];
  serverAnswers([200, signedIn], [200, { ...overview, interrupted: { at, from: at - 3 * 86_400 - 11 * 3600, ended } }]);
  render(<App />);
  const note = await screen.findByRole("note");
  expect(note.textContent).toContain("IBRAMENU was off for 3 days and 11 hours until ");
  expect(note.textContent).toContain(
    "It ended what was running then instead of carrying on late: the workflow Safe update night, a patch run (started by ada). Check those servers before you run it again.",
  );
  expect(screen.getByRole("link", { name: "See the audit log" }).getAttribute("href")).toBe("/activity");
  cleanup();
  const many = ["a", "b", "c", "d", "e", "f"];
  serverAnswers([200, signedIn], [200, { ...overview, interrupted: { at, restored: true, ended: many } }]);
  render(<App />);
  expect((await screen.findByRole("note")).textContent).toMatch(
    /^A backup of IBRAMENU was restored on .+\. What was still under way when the backup was made was ended, and nothing more was done: a, b, c, d and 2 more\. /,
  );
  cleanup();
  // Nothing is said when nothing was ended.
  serverAnswers([200, signedIn], [200, overview]);
  render(<App />);
  await screen.findByRole("rowheader", { name: "media" });
  expect(screen.queryByRole("note")).toBeNull();
});

test("says when agents are out of date, with a link to update them", async () => {
  serverAnswers([200, signedIn], [200, { ...overview, agents: { outdated: 3, ready: 2, version: "3.0.0-preview.2" } }]);
  render(<App />);
  await screen.findByText(/3 agents are out of date: 3\.0\.0-preview\.2 is available\./);
  expect(screen.getByRole("link", { name: "Update all agents" }).getAttribute("href")).toBe("/linux");
  cleanup();
  // With none that can be updated from here, the link says so.
  serverAnswers([200, signedIn], [200, { ...overview, agents: { outdated: 1, ready: 0, version: "3.0.0-preview.2" } }]);
  render(<App />);
  await screen.findByText(/1 agent is out of date/);
  expect(screen.getByRole("link", { name: "See what to do" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Update all agents" })).toBeNull();
});

test("says when alerts didn't get out, as during an outage", async () => {
  serverAnswers([200, signedIn], [200, { ...overview, alerts: { waiting: 2, failed: 1 } }]);
  render(<App />);
  await screen.findByText(/2 alerts haven't been sent yet\. IBRAMENU keeps trying for a day\. 1 alert couldn't be sent in the last day\./);
  expect(screen.getByRole("link", { name: "See why" }).getAttribute("href")).toBe("/alerts");
  cleanup();
  serverAnswers([200, signedIn], [200, { ...overview, alerts: { waiting: 1, failed: 0 } }]);
  render(<App />);
  await screen.findByText(/1 alert hasn't been sent yet\. IBRAMENU keeps trying for a day\./);
  expect(screen.queryByText(/couldn't be sent in the last day/)).toBeNull();
  cleanup();
  // Nothing about alerts while they all got out.
  serverAnswers([200, signedIn], [200, overview]);
  render(<App />);
  await screen.findByRole("rowheader", { name: "media" });
  expect(screen.queryByRole("link", { name: "See why" })).toBeNull();
});
