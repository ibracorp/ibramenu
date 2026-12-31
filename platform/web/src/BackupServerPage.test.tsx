import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { formatAway, taskWords, tokenCommands, verificationOf } from "./BackupServerPage";
import type { BackupServer, BackupServerOverview, DatastoreContents } from "./api";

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
const gib = 2 ** 30;
const now = Math.floor(Date.now() / 1000);

const server: BackupServer = { id: 1, address: "https://pbs.example.net:8007", tokenId: "ibramenu@pbs!ibramenu", version: "4.1.2" };
const overview: BackupServerOverview = {
  datastores: [
    {
      name: "tank",
      comment: "Main backups",
      total: 1000 * gib,
      used: 930 * gib,
      available: 70 * gib,
      fullAt: now + 5 * 86400 + 600,
      gc: { schedule: "daily", lastRun: now - 7000, lastState: "OK", removedBytes: 12 * gib, pendingBytes: 3 * gib, dataBytes: 4000 * gib, diskBytes: 800 * gib, badChunks: 0 },
      verifyJobs: [{ id: "v-tank", schedule: "sat 02:00", reverifyDays: 30, lastRun: now - 86400, lastState: "verification failed - please check the log for details", failed: true }],
      pruneJobs: [{ id: "p-tank", schedule: "daily", keep: "7 daily, 4 weekly", lastRun: now - 3600, lastState: "OK" }],
    },
    { name: "offsite", maintenance: "read-only", total: 0, used: 0, available: 0, verifyJobs: [], pruneJobs: [] },
  ],
  failedTasks: [{ upid: "UPID:1", kind: "backup", subject: "tank\\x3avm/101", user: "backup@pbs", startedAt: now - 3600, endedAt: now - 3500, status: "connection error: timed out" }],
  findings: [
    { level: "attention", text: "Datastore tank is 93% full.", datastore: "tank" },
    { level: "info", text: "Datastore offsite is in maintenance mode (read-only).", datastore: "offsite" },
  ],
};
const contents: DatastoreContents = {
  groups: [
    {
      kind: "vm",
      id: "101",
      note: "web",
      owner: "backup@pbs",
      count: 3,
      lastBackup: now - 3600,
      verified: 1,
      failed: 1,
      unverified: 1,
      snapshots: [
        { time: now - 3600, size: 4 * gib, protected: true, encrypted: true, note: "web" },
        { time: now - 86400, size: 4 * gib, verify: "ok", verifiedAt: now - 80000 },
        { time: now - 2 * 86400, size: 4 * gib, verify: "failed", verifiedAt: now - 90000 },
      ],
    },
    { kind: "host", id: "nas", namespace: "lab", count: 130, lastBackup: now - 60, verified: 130, failed: 0, unverified: 0, snapshots: [{ time: now - 60, verify: "ok" }] },
  ],
  snapshots: 133,
  verified: 131,
  failed: 1,
  unverified: 1,
  skipped: ["closed"],
};

test("shows a backup server: datastores, jobs, failed tasks and its backups on request", async () => {
  window.history.pushState(null, "", "/backup-server");
  const fetch = serverAnswers([200, signedIn], [200, { connections: [server] }], [200, overview], [200, contents]);
  render(<App />);
  expect(await screen.findByText("Connected, Proxmox Backup Server 4.1.2")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Backup Server" }).getAttribute("aria-current")).toBe("page");
  expect(await screen.findByText("Datastore tank is 93% full.")).toBeTruthy();
  expect(sent(fetch, 2)).toEqual(["GET", "/api/v1/backup-servers/1/overview", undefined]);

  const tank = within(screen.getByRole("group", { name: "Datastore tank" }));
  expect(tank.getByText(/930 GiB of 1000 GiB \(93%\) used, 70\.0 GiB free\. At the current rate it will be full in about 5 days\./)).toBeTruthy();
  expect(tank.getByText(/It freed 12\.0 GiB, and 3\.0 GiB more will be freed by a later run\./)).toBeTruthy();
  expect(tank.getByText(/Deduplication stores 3\.9 TiB of backups in 800 GiB \(5\.0 to 1\)\./)).toBeTruthy();
  const verify = within(tank.getByRole("region", { name: "Verification jobs of tank" }));
  expect(verify.getByText("after 30 days")).toBeTruthy();
  expect(verify.getByText(/verification failed/).className).toBe("bad");
  expect(within(tank.getByRole("region", { name: "Prune jobs of tank" })).getByText("7 daily, 4 weekly")).toBeTruthy();

  const offsite = within(screen.getByRole("group", { name: "Datastore offsite" }));
  expect(offsite.getByText("Maintenance mode: read-only")).toBeTruthy();
  expect(offsite.getByText("The token can't see how full this datastore is.")).toBeTruthy();
  expect(offsite.getByText(/No verification jobs\./)).toBeTruthy();

  const tasks = within(screen.getByRole("region", { name: "Tasks that failed on pbs.example.net:8007" }));
  expect(tasks.getByText("tank:vm/101")).toBeTruthy();
  expect(tasks.getByText("connection error: timed out")).toBeTruthy();

  // The backups are only read when a person asks for them.
  expect(fetch).toHaveBeenCalledTimes(3);
  press("Show backups in tank");
  expect(await tank.findByText(/133 backups of 2 guests and computers/)).toBeTruthy();
  expect(sent(fetch, 3)).toEqual(["GET", "/api/v1/backup-servers/1/datastores/tank/backups", undefined]);
  expect(tank.getByText(/the namespaces closed/)).toBeTruthy();
  const backups = within(tank.getByRole("region", { name: "Backups in tank" }));
  expect(backups.getByText("1 failed").className).toBe("bad");
  expect(backups.getByText("All verified").className).toBe("good");
  press("Details of the backups of VM 101");
  const details = within(backups.getByRole("group", { name: "Backups of VM 101" }));
  expect(details.getByText("never verified")).toBeTruthy();
  expect(details.getByText(/protected from pruning, encrypted/)).toBeTruthy();
  expect(details.getByText(/^verification failed/).className).toBe("bad");
  expect(details.getByText("Owned by backup@pbs on the backup server.")).toBeTruthy();
});

test("connects a backup server after its certificate and a token that can do more are confirmed", async () => {
  window.history.pushState(null, "", "/backup-server");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { connections: [] }],
    [200, { state: "confirm-certificate", fingerprint: "AB:CD" }],
    [200, { state: "confirm-rights", rights: ["Datastore.Prune"] }],
    [200, { state: "connected", connection: server }],
    [200, { connections: [server] }],
    [200, { datastores: [], failedTasks: [], findings: [], unread: ["tasks", "jobs"] }],
    [200, {}],
    [200, { connections: [] }],
  );
  render(<App />);
  expect(await screen.findByText("No backup servers connected yet.")).toBeTruthy();
  expect(screen.getByText(/proxmox-backup-manager user generate-token ibramenu@pbs ibramenu/)).toBeTruthy();
  type("Address", "pbs.example.net");
  type("Token ID", "ibramenu@pbs!ibramenu");
  type("Secret", "s3cret");
  press("Connect");
  expect(await screen.findByText(/Dashboard, Show Fingerprint/)).toBeTruthy();
  const request = { address: "pbs.example.net", tokenId: "ibramenu@pbs!ibramenu", secret: "s3cret" };
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/backup-servers", request]);
  press("Yes, this is my server");
  expect(await screen.findByText("Datastore.Prune")).toBeTruthy();
  expect(sent(fetch, 3)).toEqual(["POST", "/api/v1/backup-servers", { ...request, fingerprint: "AB:CD" }]);
  press("Connect anyway");
  expect(await screen.findByText("Connected, Proxmox Backup Server 4.1.2")).toBeTruthy();
  expect(sent(fetch, 4)).toEqual(["POST", "/api/v1/backup-servers", { ...request, fingerprint: "AB:CD", allowMore: true }]);
  // What the token may not read is said, not shown as empty.
  expect(await screen.findByText(/The token can't read the task list/)).toBeTruthy();
  expect(screen.getByText(/The token can't read the verification and prune jobs/)).toBeTruthy();
  expect(screen.getByText("This token can't see any datastore.")).toBeTruthy();

  press("Remove pbs.example.net:8007");
  press("Yes, remove pbs.example.net:8007");
  expect(await screen.findByText("No backup servers connected yet.")).toBeTruthy();
  expect(sent(fetch, 7)).toEqual(["DELETE", "/api/v1/backup-servers/1", undefined]);
});

test("a demo shows its backup server, and can't connect or remove one", async () => {
  window.history.pushState(null, "", "/backup-server");
  serverAnswers([200, { ...signedIn, demo: { name: "demo", password: "ibramenu-demo" } }], [200, { connections: [server] }], [200, overview]);
  render(<App />);
  // What is listed comes first: the form that connects a server opens from the button beside the heading.
  fireEvent.click(await screen.findByRole("button", { name: "Connect a server" }));
  expect(screen.getByText(/The demo's backup server is made up/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
  expect(screen.queryByRole("button", { name: /^Remove/ })).toBeNull();
});

test("writes the small things", () => {
  expect(verificationOf({ count: 3, verified: 3, failed: 0, unverified: 0 })).toEqual(["All verified", "good"]);
  expect(verificationOf({ count: 3, verified: 1, failed: 0, unverified: 2 })).toEqual(["1 of 3 verified", "muted"]);
  expect(verificationOf({ count: 3, verified: 0, failed: 0, unverified: 3 })).toEqual(["Never verified", "muted"]);
  expect(verificationOf({ count: 3, verified: 2, failed: 1, unverified: 0 })).toEqual(["1 failed", "bad"]);
  expect(formatAway(1000 + 3600, 1000)).toBe("in less than a day");
  expect(formatAway(1000 + 86400, 1000)).toBe("in about 1 day");
  expect(formatAway(1000 + 90 * 86400, 1000)).toBe("in about 3 months");
  expect(formatAway(1000 + 1100 * 86400, 1000)).toBe("in about 3 years");
  expect(taskWords({ kind: "garbage_collection" })).toBe("Garbage collection");
  expect(taskWords({ kind: "something-new" })).toBe("something-new");
  // Both the user and the token get the role, and nothing but Audit.
  expect(tokenCommands.match(/acl update \/ Audit --auth-id/g)).toHaveLength(2);
});
