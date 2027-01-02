import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi, beforeEach } from "vitest";
import { App } from "./App";
import { signedOutEvent } from "./api";

// The home page is at "/". These tests are about the Proxmox page, unless one goes elsewhere.
beforeEach(() => window.history.replaceState(null, "", "/proxmox"));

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

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };

test("sets up the first account", async () => {
  const fetch = serverAnswers([200, { state: "setup" }], [200, signedIn], [200, { connections: [] }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Set up IBRAMENU" });
  type("Setup code", "ABCD-EFGH-IJKL");
  type("Name", "Ada");
  type("Password", "correct horse battery");
  type("Confirm password", "correct horse");
  press("Create account");
  expect((await screen.findByRole("alert")).textContent).toBe("The two passwords don't match.");
  expect(fetch).toHaveBeenCalledTimes(1);

  type("Confirm password", "correct horse battery");
  press("Create account");
  expect(await screen.findByText("Ada")).toBeTruthy();
  const [path, options] = fetch.mock.calls[1] ?? [];
  expect(path).toBe("/api/v1/setup");
  expect(JSON.parse(String(options?.body))).toEqual({
    code: "ABCD-EFGH-IJKL",
    name: "Ada",
    password: "correct horse battery",
  });
});

test("signs in after a wrong password, and out again", async () => {
  serverAnswers(
    [200, { state: "signed-out" }],
    [403, { error: "The name or password is not right." }],
    [200, signedIn],
    [200, { connections: [] }],
    [200, { state: "signed-out" }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  const maker = screen.getByRole("link", { name: "IBRACORP™" });
  expect(maker.getAttribute("href")).toBe("https://ibracorp.io");
  expect(maker.parentElement?.textContent).toBe("Another fine product brought to you by IBRACORP™");
  type("Name", "Ada");
  type("Password", "wrong");
  press("Sign in");
  expect((await screen.findByRole("alert")).textContent).toBe("The name or password is not right.");

  press("Sign in");
  expect(await screen.findByText(/IBRAMENU 1\.2\.3/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "IBRACORP™" })).toBeTruthy();
  press("Sign out");
  expect(await screen.findByRole("heading", { name: "Sign in to IBRAMENU" })).toBeTruthy();
});

test("a demo fills in its account and says that its servers are made up", async () => {
  const demo = { name: "demo", password: "ibramenu-demo" };
  const fetch = serverAnswers([200, { state: "signed-out", demo }], [200, { ...signedIn, demo }], [200, { connections: [] }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  expect(screen.getByText(/This is a demo with made-up servers/)).toBeTruthy();
  expect(screen.queryByText(/reset-password/)).toBeNull();
  press("Sign in");
  expect((await screen.findByText(/These servers and apps are made up/)).textContent).toContain("Demo");
  expect(JSON.parse(String(fetch.mock.calls[1]?.[1]?.body))).toEqual(demo);
  // No form that would bring in a real server.
  expect(await screen.findByText(/one command on the Proxmox server sets up the connection/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Show the command" })).toBeNull();
});

test("a visitor's own demo says when it resets and where to get IBRAMENU", async () => {
  const demo = { name: "demo", password: "ibramenu-demo", ends: Date.now() + 12.5 * 60_000 };
  serverAnswers([200, { ...signedIn, demo }], [200, { connections: [] }]);
  render(<App />);
  const strip = await screen.findByLabelText("About this demo");
  expect(strip.textContent).toContain("yours alone");
  expect(strip.textContent).toContain("It resets in 13 minutes.");
  expect(screen.getByRole("link", { name: "Install IBRAMENU" }).getAttribute("href")).toContain("github.com/ibracorp/ibramenu");
  expect(screen.getByRole("link", { name: "Discord" })).toBeTruthy();
});

test("can try again when the server does not answer", async () => {
  serverAnswers();
  render(<App />);
  await screen.findByRole("button", { name: "Try again" });
  serverAnswers([200, signedIn], [200, { connections: [] }]);
  press("Try again");
  expect(await screen.findByText("Ada")).toBeTruthy();
});

const gib = 2 ** 30;
const inventory = {
  nodes: [
    { name: "pve1", online: true, cpu: 0.07, cpus: 8, memory: 12 * gib, maxMemory: 32 * gib, uptime: 86400 * 40 },
    { name: "pve2", online: false, cpu: 0, cpus: 0, memory: 0, maxMemory: 0, uptime: 0 },
  ],
  guests: [
    { id: 100, name: "docker", kind: "vm", node: "pve1", status: "running", template: false, cpu: 0.125, cpus: 4, memory: 5 * gib, maxMemory: 8 * gib, uptime: 3600, noBackup: false },
    { id: 101, name: "windows-test", kind: "vm", node: "pve1", status: "stopped", template: false, cpu: 0, cpus: 2, memory: 0, maxMemory: 4 * gib, uptime: 0, noBackup: true, backupOff: true },
    { id: 201, name: "pihole", kind: "container", node: "pve1", status: "running", template: false, cpu: 0.004, cpus: 1, memory: 96 * 2 ** 20, maxMemory: 512 * 2 ** 20, uptime: 60, noBackup: false },
    { id: 9000, name: "debian", kind: "vm", node: "pve1", status: "stopped", template: true, cpu: 0, cpus: 2, memory: 0, maxMemory: 2 * gib, uptime: 0, noBackup: true },
  ],
  storage: [
    { name: "backups", node: "", kind: "nfs", active: true, used: 700 * gib, total: 2000 * gib },
    { name: "local", node: "pve1", kind: "dir", active: true, used: 93 * gib, total: 100 * gib },
    { name: "local", node: "pve2", kind: "dir", active: false, used: 0, total: 0 },
  ],
  backupJobs: [
    { id: "a", enabled: true, schedule: "02:30", storage: "backups", covers: "All guests except 101", nextRun: 0 },
    { id: "b", enabled: false, schedule: "sun 04:00", storage: "backups", covers: "Guests 101", nextRun: 0 },
  ],
};

const cells = (name: string) =>
  Array.from(screen.getByRole("rowheader", { name }).closest("tr")?.children ?? []).map((cell) => cell.textContent);

test("guests can be filtered by type and status, and searched by name, ID or node", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", version: "8.4.1" };
  serverAnswers([200, signedIn], [200, { connections: [connection] }], [200, inventory]);
  render(<App />);
  await screen.findByRole("rowheader", { name: "docker" });
  const table = () => screen.getByRole("region", { name: "Virtual machines and containers" });
  const names = () => Array.from(table().querySelectorAll("tbody th")).map((cell) => cell.textContent);
  const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
  expect(names()).toEqual(["docker", "windows-test", "pihole", "debian"]);

  press("Containers (1)");
  expect(names()).toEqual(["pihole"]);
  expect(screen.getByText("Showing 1 of 4")).toBeTruthy();
  press("VMs (3)");
  expect(names()).toEqual(["docker", "windows-test", "debian"]);

  const status = screen.getByRole("combobox", { name: "Status" });
  fireEvent.change(status, { target: { value: "stopped" } });
  expect(names()).toEqual(["windows-test"]); // a template isn't a stopped guest
  fireEvent.change(status, { target: { value: "template" } });
  expect(names()).toEqual(["debian"]);
  fireEvent.change(status, { target: { value: "" } });
  press("All (4)");

  const box = screen.getByRole("searchbox", { name: "Search by name, ID or node" });
  fireEvent.change(box, { target: { value: "WIN" } });
  expect(names()).toEqual(["windows-test"]);
  fireEvent.change(box, { target: { value: "201" } });
  expect(names()).toEqual(["pihole"]);
  fireEvent.change(box, { target: { value: "no such guest" } });
  expect(screen.getByText(/No virtual machines or containers match/)).toBeTruthy();
  press("Clear the search");
  expect(names()).toEqual(["docker", "windows-test", "pihole", "debian"]);
});

test("shows what a Proxmox server holds", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", version: "8.4.1" };
  const fetch = serverAnswers([200, signedIn], [200, { connections: [connection] }], [200, inventory]);
  render(<App />);
  await screen.findByRole("rowheader", { name: "docker" });
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/proxmox/3/inventory");

  // Templates are not counted as machines that could be running.
  const tiles = Array.from(document.querySelectorAll(".tiles div")).map((tile) => tile.textContent);
  expect(tiles).toEqual(["Nodes online1 of 2", "Virtual machines running1 of 2", "Containers running1 of 1"]);

  expect(cells("pve1")).toEqual(["pve1", "Online", "7% of 8 CPUs", "12.0 GiB of 32.0 GiB (38%)", "40 days"]);
  expect(cells("pve2")).toEqual(["pve2", "Offline", "", "", ""]);
  expect(cells("docker")).toEqual(["100", "docker", "VM", "pve1", "Running", "13% of 4 CPUs", "5.0 GiB of 8.0 GiB (63%)", "In a backup job"]);
  expect(cells("windows-test")).toEqual(["101", "windows-test", "VM", "pve1", "Stopped", "", "", "Backup job is off"]);
  expect(cells("pihole")).toEqual(["201", "pihole", "Container", "pve1", "Running", "under 1% of 1 CPU", "96 MiB of 512 MiB (19%)", "In a backup job"]);
  expect(cells("debian")[4]).toBe("Template");
  expect(cells("All guests except 101")).toEqual(["All guests except 101", "02:30", "backups", "On", ""]);
  expect(cells("Guests 101")[3]).toBe("Off");

  // The template has no backup job either, but it is not worth a warning.
  const attention = Array.from(document.querySelectorAll(".attention li")).map((line) => line.textContent);
  expect(attention).toEqual([
    "Node pve2 is offline.",
    "Storage local on pve1 is 93% full.",
    "Storage local on pve2 is unavailable.",
    "The only backup job for windows-test (101) is turned off. Turn it on in Proxmox, under Datacenter, Backup.",
  ]);
  expect(cells("backups")).toEqual(["backups", "All nodes", "nfs", "Available", "700 GiB of 2.0 TiB (35%)"]);
});

test("says so when a server holds nothing, or cannot be read", async () => {
  const one = { id: 1, address: "https://a.example.net:8006", tokenId: "a@pve!b", version: "8.4.1" };
  const two = { id: 2, address: "https://b.example.net:8006", tokenId: "a@pve!b", version: "9.0.3" };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      const answers: Record<string, [number, object]> = {
        "/api/v1/session": [200, signedIn],
        "/api/v1/proxmox": [200, { connections: [one, two] }],
        "/api/v1/proxmox/1/inventory": [200, { nodes: [], guests: [], storage: [], backupJobs: [] }],
        "/api/v1/proxmox/2/inventory": [422, { error: "Proxmox does not let the token read this." }],
      };
      const [code, body] = answers[path] ?? [404, {}];
      return new Response(JSON.stringify(body), { status: code });
    }),
  );
  render(<App />);
  expect(await screen.findByText("There are no virtual machines or containers.")).toBeTruthy();
  expect(screen.getByText("Nothing needs attention.")).toBeTruthy();
  expect(screen.getByText("There are no backup jobs.")).toBeTruthy();
  expect(await screen.findByText("Proxmox does not let the token read this.")).toBeTruthy();
});

test("connects a Proxmox server after confirming its certificate and rights", async () => {
  const connection = { id: 1, address: "https://pve.example.net:8006", tokenId: "ibramenu@pve!ibramenu", version: "8.4.1" };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { connections: [] }],
    [200, { state: "confirm-certificate", fingerprint: "AB:CD" }],
    [200, { state: "confirm-rights", rights: ["VM.PowerMgmt"] }],
    [200, { state: "connected", connection }],
    [200, { connections: [connection] }],
    [200, inventory],
  );
  render(<App />);
  await screen.findByText("No Proxmox servers connected yet.");
  press("Enter a token manually instead");
  type("Address", "pve.example.net");
  type("Token ID", "ibramenu@pve!ibramenu");
  type("Secret", "my-secret");
  press("Connect");

  expect(await screen.findByText("AB:CD")).toBeTruthy();
  press("Yes, this is my server");
  expect(await screen.findByText("VM.PowerMgmt")).toBeTruthy();
  press("Connect anyway");
  expect(await screen.findByText("Connected, Proxmox VE 8.4.1")).toBeTruthy();
  expect(await screen.findByRole("rowheader", { name: "docker" })).toBeTruthy();

  const sent = fetch.mock.calls.slice(2, 5).map(([, options]) => JSON.parse(String(options?.body)));
  const typed = { address: "pve.example.net", tokenId: "ibramenu@pve!ibramenu", secret: "my-secret" };
  expect(sent).toEqual([typed, { ...typed, fingerprint: "AB:CD" }, { ...typed, fingerprint: "AB:CD", allowChanges: true }]);
  expect((screen.getByLabelText("Secret") as HTMLInputElement).value).toBe("");
});

test("keeps what was typed when the certificate is not confirmed", async () => {
  serverAnswers([200, signedIn], [200, { connections: [] }], [200, { state: "confirm-certificate", fingerprint: "AB:CD" }]);
  render(<App />);
  await screen.findByText("No Proxmox servers connected yet.");
  press("Enter a token manually instead");
  type("Address", "pve.example.net");
  type("Token ID", "ibramenu@pve!ibramenu");
  type("Secret", "my-secret");
  press("Connect");
  await screen.findByText("AB:CD");
  press("Cancel");
  expect(screen.queryByText("AB:CD")).toBeNull();
  expect((screen.getByLabelText("Address") as HTMLInputElement).value).toBe("pve.example.net");
});

test("shows a server that does not answer, and removes it", async () => {
  const connection = { id: 7, address: "https://pve.example.net:8006", tokenId: "a@pve!b", problem: "Could not reach it." };
  const fetch = serverAnswers([200, signedIn], [200, { connections: [connection] }], [200, {}], [200, { connections: [] }]);
  render(<App />);
  expect(await screen.findByText("Could not reach it.")).toBeTruthy();
  press("Remove pve.example.net:8006");
  press("Yes, remove pve.example.net:8006");
  expect(await screen.findByText("No Proxmox servers connected yet.")).toBeTruthy();
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/proxmox/7");
  expect(fetch.mock.calls[2]?.[1]?.method).toBe("DELETE");
});

test("says so when the token may not read the backup jobs", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", version: "8.4.1" };
  const guest = { ...inventory.guests[0], noBackup: false };
  serverAnswers(
    [200, signedIn],
    [200, { connections: [connection] }],
    [200, { nodes: [], guests: [guest], storage: [], backupJobs: [], backupProblem: "The backup jobs could not be read." }],
  );
  render(<App />);
  await screen.findByRole("rowheader", { name: "docker" });
  expect(screen.getByText("The backup jobs could not be read.")).toBeTruthy();
  expect(cells("docker")[7]).toBe("");
  expect(screen.queryByText("Backup jobs")).toBeNull();
});

/** Lets the server answer by method and path. Returns the requests that were made. */
function serverRoutes(routes: Record<string, () => [number, object]>) {
  const requests: { route: string; body?: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      const route = `${options?.method} ${path.replace("/api/v1", "")}`;
      requests.push({ route, body: options?.body ? JSON.parse(String(options.body)) : undefined });
      const [code, body] = routes[route]?.() ?? [404, { error: `no answer for ${route}` }];
      return new Response(JSON.stringify(body), { status: code });
    }),
  );
  return requests;
}

test("turns actions on with a second token, after a warning about its rights", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", version: "8.4.1" };
  let actionTokenId: string | undefined;
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [{ ...connection, actionTokenId }] }],
    "GET /proxmox/3/inventory": () => [200, inventory],
    "GET /proxmox/3/jobs": () => [200, { jobs: [] }],
    "PUT /proxmox/3/action-token": () => {
      const { allowMore } = (requests.at(-1)?.body ?? {}) as { allowMore?: boolean };
      if (!allowMore) return [200, { state: "confirm-rights", rights: ["VM.Allocate"] }];
      actionTokenId = "ops@pve!actions";
      return [200, { state: "saved", connection: { ...connection, actionTokenId } }];
    },
    "DELETE /proxmox/3/action-token": () => {
      actionTokenId = undefined;
      return [200, {}];
    },
  });
  render(<App />);
  await screen.findByRole("rowheader", { name: "docker" });
  // Without the second token there is nothing to press, and nothing asks for jobs.
  expect(screen.getByText("Actions are off: IBRAMENU has read-only access to this server.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Start windows-test" })).toBeNull();
  expect(requests.some((request) => request.route.endsWith("/jobs"))).toBe(false);

  press("Turn on actions for pve.example.net:8006");
  type("Action token ID", "ops@pve!actions");
  type("Action token secret", "my-secret");
  press("Turn on actions");
  expect(await screen.findByText("VM.Allocate")).toBeTruthy();
  press("Use it anyway");
  expect(await screen.findByText("Actions are on, with token ops@pve!actions.")).toBeTruthy();
  expect(await screen.findByRole("button", { name: "Start windows-test" })).toBeTruthy();
  expect(requests.filter((request) => request.route.startsWith("PUT")).map((request) => request.body)).toEqual([
    { tokenId: "ops@pve!actions", secret: "my-secret" },
    { tokenId: "ops@pve!actions", secret: "my-secret", allowMore: true },
  ]);

  press("Turn off actions for pve.example.net:8006");
  expect(await screen.findByText("Actions are off: IBRAMENU has read-only access to this server.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Start windows-test" })).toBeNull();
});

test("starts a guest at once, and asks before stopping one", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" };
  const job = { id: 1, user: "Ada", guestId: 0, guestName: "", state: "running", startedAt: 1798511400 };
  let jobs: object[] = [];
  let answer: [number, object] = [202, {}];
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [connection] }],
    "GET /proxmox/3/inventory": () => [200, inventory],
    "GET /proxmox/3/jobs": () => [200, { jobs }],
    "POST /proxmox/3/guests/101/actions": () => answer,
    "POST /proxmox/3/guests/201/actions": () => answer,
  });
  const sent = () => requests.filter((request) => request.route.startsWith("POST"));
  render(<App />);
  await screen.findByRole("button", { name: "Start windows-test" });

  // Each guest only offers what fits its state, and a template offers nothing.
  const buttons = (name: string) => Array.from(screen.getByRole("rowheader", { name }).closest("tr")?.querySelectorAll("button") ?? []).map((b) => b.textContent);
  expect(buttons("docker")).toEqual(["Shut down", "Restart", "Stop", "More", "Snapshots", "Backups"]);
  expect(buttons("windows-test")).toEqual(["Start", "More", "Snapshots", "Backups"]);
  // A template offers no action, only the rest of its card on a phone.
  expect(buttons("debian")).toEqual(["More"]);

  // Stopping asks first, and Cancel sends nothing.
  press("Stop pihole");
  expect(screen.getByText(/like pulling the power cord/)).toBeTruthy();
  press("Cancel");
  expect(screen.queryByText(/like pulling the power cord/)).toBeNull();
  expect(sent()).toEqual([]);

  press("Stop pihole");
  jobs = [{ ...job, action: "stop", guestId: 201, guestName: "pihole" }];
  answer = [202, jobs[0] as object];
  press("Yes, stop pihole");
  expect(await screen.findByText("Running…")).toBeTruthy();
  expect(sent()).toEqual([{ route: "POST /proxmox/3/guests/201/actions", body: { action: "stop" } }]);
  // While it runs, the row says so under its buttons, which are switched off but keep their place.
  const row = () => screen.getByRole("rowheader", { name: "pihole" }).closest("tr") as HTMLElement;
  expect(within(row()).getByRole("status").textContent).toBe("Stopping…");
  expect(screen.getByRole("button", { name: "Stop pihole" }).getAttribute("aria-disabled")).toBe("true");
  press("Restart pihole");
  expect(screen.queryByText(/interrupted while it restarts/)).toBeNull();

  // Proxmox finishes it, and the next look shows the result.
  jobs = [{ ...jobs[0], state: "failed", detail: "the container is locked" }];
  expect(await screen.findByText("Failed: the container is locked", {}, { timeout: 4000 })).toBeTruthy();
  expect(buttons("pihole")).toEqual(["Shut down", "Restart", "Stop", "More", "Snapshots", "Backups", "×"]);
  // The failure is in the guest's own row, where the person pressed, until they dismiss it.
  expect(within(row()).getByRole("alert").textContent).toBe("Couldn't stop it: the container is locked");
  expect(screen.getByRole("button", { name: "Stop pihole" }).getAttribute("aria-disabled")).toBe("false");
  fireEvent.click(within(row()).getByRole("button", { name: "Dismiss" }));
  expect(screen.queryByRole("alert")).toBeNull();

  // Starting needs no second click. A refusal of the server is shown.
  answer = [409, { error: "Another action for this guest is still running." }];
  press("Start windows-test");
  expect((await screen.findByRole("alert")).textContent).toBe("Couldn't start it: Another action for this guest is still running.");
  expect(sent().at(-1)).toEqual({ route: "POST /proxmox/3/guests/101/actions", body: { action: "start" } });
});

test("on a phone the guests come before the nodes and storage, and a guest's card is short until More is pressed", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" };
  serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [connection] }],
    "GET /proxmox/3/inventory": () => [200, inventory],
    "GET /proxmox/3/jobs": () => [200, { jobs: [] }],
  });
  const before = (first: Element, second: Element) => !!(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);

  const screenIs = (narrow: boolean) =>
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: narrow && query === "(max-width: 64rem)", addEventListener: () => {}, removeEventListener: () => {} }));

  // On a wide screen the nodes and storage stand above the guests, as before.
  screenIs(false);
  const { unmount } = render(<App />);
  const wideGuests = await screen.findByRole("heading", { name: "Virtual machines and containers" });
  expect(before(screen.getByRole("heading", { name: "Nodes" }), wideGuests)).toBe(true);
  expect(document.querySelector("details.fold")).toBeNull();
  unmount();

  screenIs(true);
  render(<App />);
  const guests = await screen.findByRole("heading", { name: "Virtual machines and containers" });
  const fold = document.querySelector("details.fold") as HTMLDetailsElement;
  expect(fold.open).toBe(false);
  expect(fold.querySelector("summary")?.textContent).toBe("Nodes, storage and graphs");
  expect(within(fold).getByRole("heading", { name: "Nodes", hidden: true })).toBeTruthy();
  expect(before(guests, fold)).toBe(true);

  // The style sheet shortens a card by these marks: "more" on the row, "lesser" on what the short card leaves out.
  const row = screen.getByRole("rowheader", { name: "docker" }).closest("tr") as HTMLElement;
  expect(row.classList.contains("more")).toBe(false);
  expect(row.querySelectorAll("td.lesser").length).toBe(4);
  const more = screen.getByRole("button", { name: "More about docker" });
  expect(more.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(more);
  expect(row.classList.contains("more")).toBe(true);
  expect(more.getAttribute("aria-expanded")).toBe("true");
  expect(more.textContent).toBe("Less");
  // Opening a guest's snapshots shows its whole card too.
  press("Snapshots of pihole");
  expect((screen.getByRole("rowheader", { name: "pihole" }).closest("tr") as HTMLElement).classList.contains("more")).toBe(true);
});

test("takes a snapshot, and asks for the guest's name and the password before rolling back", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" };
  const old = { name: "clean-install", description: "Fresh", time: 1790000000, memory: false };
  let snapshots = [old];
  let jobs: object[] = [];
  let answer: () => [number, object] = () => [202, {}];
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [connection] }],
    "GET /proxmox/3/inventory": () => [200, inventory],
    "GET /proxmox/3/jobs": () => [200, { jobs }],
    "GET /proxmox/3/guests/100/snapshots": () => [200, { snapshots }],
    "POST /proxmox/3/guests/100/actions": () => answer(),
  });
  const sent = () => requests.filter((request) => request.route.startsWith("POST")).map((request) => request.body);
  const job = { id: 1, user: "Ada", guestId: 100, guestName: "docker", state: "running", startedAt: 1798511400 };
  render(<App />);
  await screen.findByRole("button", { name: "Snapshots of docker" });
  press("Snapshots of docker");
  expect(await screen.findByRole("rowheader", { name: "clean-install" })).toBeTruthy();

  // Taking a snapshot needs only a name.
  type("Name of the new snapshot", "before-update");
  type("Description", "Before the update");
  answer = () => {
    jobs = [{ ...job, action: "snapshot", subject: "before-update" }];
    return [202, jobs[0] as object];
  };
  press("Take snapshot");
  expect(await screen.findByText("Take snapshot before-update")).toBeTruthy();
  expect(sent()).toEqual([{ action: "snapshot", snapshot: "before-update", description: "Before the update" }]);
  const panel = within(screen.getByRole("group", { name: "Snapshots of docker (100)" }));

  // When it is done, the list is read again.
  snapshots = [old, { name: "before-update", description: "Before the update", time: 1798511400, memory: false }];
  jobs = [{ ...jobs[0], state: "ok" }];
  expect(await screen.findByRole("rowheader", { name: "before-update" }, { timeout: 4000 })).toBeTruthy();
  // The panel says how it ended, under the button that was pressed, and the guest's row leaves it to the panel.
  expect(panel.getByText("Snapshot taken").getAttribute("role")).toBe("status");
  expect(screen.getAllByText("Snapshot taken")).toHaveLength(1);

  // Rolling back explains what is lost, and a wrong password is refused by the server.
  press("Roll back to clean-install");
  expect(screen.getByText(/is lost for good/)).toBeTruthy();
  type("Name of the guest", "docker");
  type("Your password", "wrong");
  answer = () => [403, { error: "The password is not right." }];
  press("Roll back docker");
  expect((await screen.findByRole("alert")).textContent).toBe("The password is not right.");

  type("Your password", "correct horse battery");
  answer = () => {
    jobs = [{ ...job, id: 2, action: "rollback", subject: "clean-install" }, ...jobs];
    return [202, jobs[0] as object];
  };
  press("Roll back docker");
  expect(await screen.findByText("Roll back to clean-install")).toBeTruthy();
  expect(sent().at(-1)).toEqual({ action: "rollback", snapshot: "clean-install", confirm: "docker", password: "correct horse battery" });
  // The form with the password is gone.
  expect(screen.queryByLabelText("Your password")).toBeNull();
});

test("shows the backups of a guest, and makes one now", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" };
  let backups = [{ storage: "backups", time: 1798425000, size: 21 * gib, notes: "docker", protected: false }];
  let jobs: object[] = [];
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [connection] }],
    // Only the shared storage allows backups.
    "GET /proxmox/3/inventory": () => [
      200,
      { ...inventory, storage: inventory.storage.map((place) => ({ ...place, backups: place.name === "backups" })) },
    ],
    "GET /proxmox/3/jobs": () => [200, { jobs }],
    "GET /proxmox/3/guests/100/backups": () => [200, { backups }],
    "POST /proxmox/3/guests/100/actions": () => {
      jobs = [{ id: 1, user: "Ada", guestId: 100, guestName: "docker", state: "running", startedAt: 1798511400, action: "backup", subject: "backups" }];
      return [202, jobs[0] as object];
    },
  });
  render(<App />);
  await screen.findByRole("button", { name: "Backups of docker" });
  press("Backups of docker");
  expect(await screen.findByText("21.0 GiB")).toBeTruthy();
  // Only storage that allows backups is offered.
  const options = Array.from(screen.getByLabelText("Storage for the backup").querySelectorAll("option")).map((option) => option.textContent);
  expect(options).toEqual(["backups"]);

  fireEvent.change(screen.getByLabelText("Backup mode"), { target: { value: "stop" } });
  press("Back up now");
  expect(await screen.findByText("Back up to backups")).toBeTruthy();
  expect(requests.filter((request) => request.route.startsWith("POST")).map((request) => request.body)).toEqual([
    { action: "backup", storage: "backups", mode: "stop" },
  ]);
  // While it runs, a second backup cannot be asked for.
  expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();

  // When it is done, the list is read again.
  backups = [{ storage: "backups", time: 1798511400, size: 22 * gib, notes: "", protected: false }, ...backups];
  jobs = [{ ...jobs[0], state: "ok" }];
  expect(await screen.findByText("22.0 GiB", {}, { timeout: 4000 })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Back up now" })).toBeTruthy();
});

test("restores a backup as a new guest", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" };
  let connections = [connection];
  const volume = "backups:backup/vzdump-qemu-100-2026_12_28-02_30_00.vma.zst";
  let jobs: object[] = [];
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections }],
    "GET /proxmox/3/inventory": () => [200, inventory],
    "GET /proxmox/3/jobs": () => [200, { jobs }],
    "GET /proxmox/3/guests/100/backups": () => [
      200,
      {
        backups: [
          { storage: "backups", volume, time: 1798425000, size: 21 * gib, notes: "docker", protected: false },
          // Proxmox named this one in a way IBRAMENU doesn't pass on.
          { storage: "backups", volume: "", time: 1798338600, size: 20 * gib, notes: "", protected: false },
        ],
      },
    ],
    "GET /proxmox/3/create-options": () => [
      200,
      {
        nextId: 102,
        nodes: [
          {
            name: "pve1",
            cpus: 8,
            maxMemoryMb: 32768,
            bridges: ["vmbr0"],
            containerStorage: [{ name: "local", free: 85 * gib }],
            vmStorage: [
              { name: "local", free: 85 * gib },
              { name: "fast", free: 400 * gib },
            ],
            containerTemplates: [],
            vmTemplates: [],
          },
        ],
      },
    ],
    "POST /proxmox/3/guests/100/restore": () => {
      jobs = [{ id: 1, user: "Ada", guestId: 100, guestName: "docker", state: "running", startedAt: 1798511400, action: "restore", subject: "140" }];
      return [202, jobs[0] as object];
    },
  });
  const view = render(<App />);
  await screen.findByRole("button", { name: "Backups of docker" });
  press("Backups of docker");
  // Without a create token, the page says how to turn restoring on.
  expect(await screen.findByText(/To restore backups, press "Change permissions"/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^Restore the backup/ })).toBeNull();
  view.unmount();
  // The address remembers the open backups, as it would after a reload. This part starts from the page itself.
  expect(window.location.pathname).toBe("/proxmox/3/100/backups");
  window.history.replaceState(null, "", "/proxmox");

  connections = [{ ...connection, createTokenId: "new@pve!create" } as typeof connection];
  render(<App />);
  await screen.findByRole("button", { name: "Backups of docker" });
  press("Backups of docker");
  await screen.findByText("21.0 GiB");
  // Only a backup that can be named to Proxmox gets the button.
  expect(screen.getAllByRole("button", { name: /^Restore the backup/ })).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: /^Restore the backup/ }));
  expect(await screen.findByText(/docker \(100\) isn't changed and nothing is overwritten/)).toBeTruthy();

  // Proxmox's next free ID is filled in, and only storage for a virtual machine's disks is offered.
  const newId = (await screen.findByLabelText("ID of the new guest")) as HTMLInputElement;
  expect(newId.value).toBe("102");
  const options = Array.from(screen.getByLabelText("Storage for the new guest's disks").querySelectorAll("option")).map((option) => option.textContent);
  expect(options).toEqual(["local (85.0 GiB free)", "fast (400 GiB free)"]);
  fireEvent.change(newId, { target: { value: "140" } });
  fireEvent.change(screen.getByLabelText("Storage for the new guest's disks"), { target: { value: "fast" } });
  press("Restore as a new guest");

  expect(await screen.findByText("Restore a backup as new guest 140")).toBeTruthy();
  expect(requests.filter((request) => request.route.startsWith("POST")).map((request) => request.body)).toEqual([
    { volume, newId: 140, storage: "fast" },
  ]);
  // While it runs, the form is gone and no second restore can be asked for.
  expect(screen.queryByLabelText("ID of the new guest")).toBeNull();
  expect(screen.queryByRole("button", { name: /^Restore the backup/ })).toBeNull();
});

test("shows all actions and the audit log on their own page", async () => {
  const job = { id: 9, address: "https://pve.example.net:8006", user: "Ada", action: "rollback", subject: "clean-install", guestId: 100, guestName: "docker", state: "failed", detail: "the disk is in use", startedAt: 1798511400 };
  const entry = { id: 5, at: 1798511400, user: "Ada", action: "stop guest", target: "https://pve.example.net:8006 vm 100 (docker)", result: "refused: This guest is not running." };
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [] }],
    "GET /activity/jobs": () => [200, { jobs: [job], more: true }],
    "GET /activity/jobs?before=9": () => [200, { jobs: [{ ...job, id: 8, action: "start", subject: undefined, state: "ok", detail: undefined, guestId: 101, guestName: "windows-test" }], more: false }],
    "GET /activity/audit": () => [200, { entries: [entry], more: false }],
  });
  render(<App />);
  await screen.findByText("No Proxmox servers connected yet.");
  fireEvent.click(screen.getByRole("link", { name: "Activity" }));
  expect(await screen.findByRole("heading", { name: "Activity" })).toBeTruthy();
  expect(window.location.pathname).toBe("/activity");
  expect(cells("docker (100)")).toEqual([expect.any(String), "pve.example.net:8006", "Roll back to clean-install", "docker (100)", "Ada", "Failed: the disk is in use"]);
  expect(screen.getByText("refused: This guest is not running.")).toBeTruthy();
  expect(screen.getByText("pve.example.net:8006 vm 100 (docker)")).toBeTruthy();
  // The audit log has no older lines, the actions have.
  expect(screen.queryByRole("button", { name: "Show older entries" })).toBeNull();
  press("Show older actions");
  expect(await screen.findByRole("rowheader", { name: "windows-test (101)" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Show older actions" })).toBeNull();
  expect(requests.map((request) => request.route)).toContain("GET /activity/jobs?before=9");

  // Back in the browser returns to the servers.
  window.history.pushState(null, "", "/proxmox");
  fireEvent.popState(window);
  expect(await screen.findByRole("heading", { name: "Proxmox servers" })).toBeTruthy();
});

const linuxHost = {
  id: 4,
  name: "media",
  connected: true,
  lastSeen: 1798430000,
  agentVersion: "3.0.0",
  limits: { system: "read-only", services: "off", docker: "read-only" },
  facts: {
    hostname: "media", os: "Debian GNU/Linux 12 (bookworm)", kernel: "6.8.12-4-pve", arch: "amd64", virtualization: "lxc",
    uptimeSeconds: 86400 * 3, cpus: 2, load1: 0.4, memoryTotal: 2 * gib, memoryUsed: gib, diskTotal: 100 * gib, diskUsed: 95 * gib,
    rebootRequired: true,
  },
};
const agentPort = { port: "8443", pin: "sha256//abc=", architectures: ["amd64", "arm64"] };

test("lists Linux servers and removes one", async () => {
  const quiet = { id: 5, name: "quiet", connected: false, lastSeen: 0, limits: { system: "off", services: "off", docker: "off" } };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { connections: [] }],
    [200, { hosts: [linuxHost, quiet], agentPort }],
    [200, {}],
    [200, { hosts: [quiet], agentPort }],
  );
  render(<App />);
  await screen.findByText("No Proxmox servers connected yet.");
  fireEvent.click(screen.getByRole("link", { name: "Linux servers" }));
  await screen.findByText("Connected, agent 3.0.0");
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/hosts");
  expect(window.location.pathname).toBe("/linux");

  const card = screen.getByText("media").closest("li")!;
  expect(card.textContent).toContain("Debian GNU/Linux 12 (bookworm), container (LXC), amd64");
  expect(Array.from(card.querySelectorAll(".facts div")).map((tile) => tile.textContent)).toEqual([
    "Memory1.0 GiB of 2.0 GiB (50%)",
    "Disk95.0 GiB of 100 GiB (95%)",
    "Load0.40 on 2 CPUs",
    "Uptime3 days",
  ]);
  expect(card.textContent).toContain("Reboot needed");
  expect(card.textContent).toContain("Disk 95% full");
  expect(card.textContent).toContain("Access: system read-only, services off, Docker read-only.");

  const other = screen.getByText("quiet").closest("li")!;
  expect(other.textContent).toContain("Waiting for the agent to connect (up to a minute)");
  expect(other.textContent).toContain("System access is off on this server.");

  press("Remove media");
  expect(card.textContent).toContain("ibramenu-agent uninstall");
  press("Yes, remove media");
  await vi.waitFor(() => expect(screen.queryByText("media")).toBeNull());
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/hosts/4");
  expect(fetch.mock.calls[3]?.[1]?.method).toBe("DELETE");
  window.history.replaceState(null, "", "/");
});

test("shows the command that adds a Linux server", async () => {
  window.history.replaceState(null, "", "/linux");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [], agentPort }],
    [200, { code: "CODE123", expiresAt: 1798430000 }],
  );
  render(<App />);
  await screen.findByText("No Linux servers added yet.");

  type("IBRAMENU address, as seen from the server", "http://ibramenu.lan");
  press("Show the command");
  expect((await screen.findByRole("alert")).textContent).toContain("Enter the hostname or IP address");
  expect(fetch).toHaveBeenCalledTimes(2); // no code was made

  type("IBRAMENU address, as seen from the server", "192.0.2.20");
  press("Show the command");
  const command = (await screen.findByTestId("install-command")).textContent;
  expect(command).toBe(
    "curl -fsSk --pinnedpubkey 'sha256//abc=' 'https://192.0.2.20:8443'/agent/v1/install.sh | $(command -v sudo) sh -s -- " +
      "--server 'https://192.0.2.20:8443' --pin 'sha256//abc=' --code 'CODE123' " +
      "--system read-only --services read-only --docker read-only",
  );
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/hosts/codes");
  window.history.replaceState(null, "", "/");
});

test("says when no Linux server can be added", async () => {
  window.history.replaceState(null, "", "/linux");
  serverAnswers([200, signedIn], [200, { hosts: [] }]);
  render(<App />);
  expect(await screen.findByText(/The agent port is off/)).toBeTruthy();
  cleanup();

  serverAnswers([200, signedIn], [200, { hosts: [], agentPort: { ...agentPort, architectures: [] } }]);
  render(<App />);
  expect(await screen.findByText(/No agent binaries found/)).toBeTruthy();
  window.history.replaceState(null, "", "/");
});

test("shows the services of a Linux server and the log of one", async () => {
  window.history.replaceState(null, "", "/linux");
  const services = [
    { unit: "nginx.service", description: "A high performance web server", active: "failed", sub: "failed" },
    { unit: "apt-daily.service", description: "Daily apt download activities", active: "inactive", sub: "dead" },
    { unit: "cron.service", description: "Regular background program processing daemon", active: "active", sub: "running" },
    { unit: "networking.service", description: "Raise network interfaces", active: "active", sub: "exited" },
  ];
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [{ ...linuxHost, limits: { ...linuxHost.limits, services: "read-only" } }], agentPort }],
    [200, { services }],
    [200, { unit: "nginx.service", text: "line one\nline two\n", cut: true }],
    [422, { error: 'The server refused: this host allows "off" for its services' }],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Services on media");
  await screen.findByText("1 service has failed. 1 running.");
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/hosts/4/services");

  // Failed and running services are shown first. The others are one tick away.
  const names = () => Array.from(document.querySelectorAll("tbody th")).map((cell) => cell.textContent);
  expect(names()).toEqual(["nginx", "cron"]);
  expect(cells("nginx").slice(0, 3)).toEqual(["nginx", "Failed", "A high performance web server"]);
  fireEvent.click(screen.getByLabelText(/Also show stopped services/));
  expect(names()).toEqual(["nginx", "apt-daily", "cron", "networking"]);
  expect(cells("apt-daily")[1]).toBe("Stopped");
  expect(cells("networking")[1]).toBe("Active (exited)");
  type("Filter", "DAILY");
  expect(names()).toEqual(["apt-daily"]);
  type("Filter", "");

  press("Log of nginx");
  const log = await screen.findByLabelText("Log of nginx.service");
  expect(log.textContent).toBe("line one\nline two\n");
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/hosts/4/services/nginx.service/log?lines=200");
  expect(screen.getByText(/Earlier lines were cut/)).toBeTruthy();

  press("Log of cron");
  expect((await screen.findByRole("alert")).textContent).toContain("The server refused");
  expect(screen.queryByLabelText("Log of nginx.service")).toBeNull();
  window.history.replaceState(null, "", "/");
});

test("offers no services for a server that keeps them to itself", async () => {
  window.history.replaceState(null, "", "/linux");
  const away = { ...linuxHost, id: 9, name: "away", connected: false, limits: { ...linuxHost.limits, services: "read-only" } };
  serverAnswers([200, signedIn], [200, { hosts: [linuxHost, away], agentPort }]);
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  expect(screen.queryByRole("button", { name: /^Services on/ })).toBeNull();
  window.history.replaceState(null, "", "/");
});

const waiting = {
  updates: [
    { name: "libssl3", current: "3.0.11-1", new: "3.0.15-1", security: true },
    { name: "linux-image-6.1.0-28-amd64", new: "6.1.119-1" },
    { name: "nginx", current: "1.22.1-9", new: "1.22.1-10" },
  ],
  rebootRequired: false,
  listsAt: Math.floor(Date.now() / 1000) - 3600,
};
const installJob = {
  id: 7, hostId: 4, hostName: "media", user: "Ada", action: "install-updates", subject: "2 packages",
  state: "queued", startedAt: 1_800_000_000,
};

test("approves and installs updates on a Linux server", async () => {
  window.history.replaceState(null, "", "/linux");
  const managed = { ...linuxHost, limits: { system: "manage", services: "manage", docker: "off" } };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [managed], agentPort }],
    [200, waiting],
    [200, { jobs: [] }],
    [409, { error: "Another change is in progress on this server. Wait for it to finish." }],
    [202, installJob],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Updates for media");
  await screen.findByText("3 updates are pending, 1 of them security updates.");
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/hosts/4/updates");
  expect(cells("libssl3")).toEqual(["", "libssl3", "3.0.11-1", "3.0.15-1", "Security"]);
  expect(cells("linux-image-6.1.0-28-amd64")[2]).toBe("New dependency");
  expect(screen.getByText(/Package lists refreshed/).className).toBe("muted");

  // Everything is ticked at first. One is left out, and nothing is sent before the person says yes.
  fireEvent.click(screen.getByLabelText("Install nginx"));
  press("Install 2 updates");
  expect(screen.getByText(/Install these 2 updates on media\?/)).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(4);
  press("Yes, install");
  expect((await screen.findByRole("alert")).textContent).toContain("Another change is in progress");
  press("Yes, install");
  await screen.findByText("Waiting for the server");
  const sent = fetch.mock.calls[5];
  expect(sent?.[0]).toBe("/api/v1/hosts/4/updates/install");
  expect(JSON.parse(String(sent?.[1]?.body))).toEqual({
    packages: [
      { name: "libssl3", version: "3.0.15-1" },
      { name: "linux-image-6.1.0-28-amd64", version: "6.1.119-1" },
    ],
  });
  expect(screen.getByText("Install updates 2 packages")).toBeTruthy();
  expect(screen.queryByText("Yes, install")).toBeNull();
  // No second change is offered while one is under way.
  expect(screen.getByRole("button", { name: "Refresh package lists" }).getAttribute("aria-disabled")).toBe("true");
  window.history.replaceState(null, "", "/");
});

test("shows how a change on a Linux server ended", async () => {
  window.history.replaceState(null, "", "/linux");
  const managed = { ...linuxHost, limits: { system: "manage", services: "manage", docker: "off" } };
  serverAnswers(
    [200, signedIn],
    [200, { hosts: [managed], agentPort }],
    [200, { updates: [], listsAt: 0 }],
    [200, {
      jobs: [
        { ...installJob, state: "failed", detail: "The server refused: nginx is no longer offered at the approved version 1.22.1-9, so nothing was installed" },
        { ...installJob, id: 6, subject: "nginx 1.22.1-10", state: "ok", output: "Setting up nginx (1.22.1-10) ...\n", rebootRequired: true },
        { ...installJob, id: 5, action: "refresh-lists", subject: "", state: "unknown", detail: "The server's agent never said how this ended." },
      ],
    }],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Updates for media");
  await screen.findByText("No pending updates.");
  expect(screen.getByText(/Package lists not refreshed yet. There may be newer updates/).className).toBe("bad");
  expect(await screen.findByText(/nginx is no longer offered at the approved version/)).toBeTruthy();
  expect(screen.getByText("Failed").className).toBe("bad");
  expect(screen.getByText("Outcome unknown").className).toBe("bad");
  expect(within(screen.getByText("Done").closest("li")!).getByText("Reboot needed")).toBeTruthy();
  expect(document.querySelector("details pre")?.textContent).toBe("Setting up nginx (1.22.1-10) ...\n");
  expect(screen.queryByRole("button", { name: /^Install/ })).toBeNull();
  window.history.replaceState(null, "", "/");
});

test("offers to finish an interrupted install, and no other install until then", async () => {
  window.history.replaceState(null, "", "/linux");
  const managed = { ...linuxHost, limits: { system: "manage", services: "manage", docker: "off" } };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [managed], agentPort }],
    [200, { ...waiting, interrupted: true }],
    [200, { jobs: [] }],
    [202, { ...installJob, id: 9, action: "finish-install", subject: "", state: "queued" }],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Updates for media");
  expect(await screen.findByText(/An earlier install on this server was interrupted/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^Install/ })).toBeNull();
  await act(async () => {});
  press("Finish the interrupted install");
  await screen.findByText("Waiting for the server");
  expect(fetch.mock.calls[4]?.[0]).toBe("/api/v1/hosts/4/updates/finish");
  expect(screen.getAllByText(/Finish the interrupted install/).length).toBe(2);
  expect(screen.getByRole("button", { name: "Finish the interrupted install" }).getAttribute("aria-disabled")).toBe("true");
  window.history.replaceState(null, "", "/");
});

test("says when two machines share a server's key, and when its policy file is broken", async () => {
  window.history.replaceState(null, "", "/linux");
  const off = { system: "off", services: "off", docker: "off" };
  serverAnswers(
    [200, signedIn],
    [200, { hosts: [{ ...linuxHost, limits: off, facts: undefined, twoMachines: true, policyProblem: "/etc/ibramenu-agent/policy.json: invalid character" }], agentPort }],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  expect(screen.getByText(/Two machines are using this server's key/).textContent).toContain("/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall");
  expect(screen.getByText(/This server's policy file can't be used, so everything is off: \/etc\/ibramenu-agent\/policy.json: invalid character\./).textContent).toContain(
    "allow --replace system=read-only services=read-only docker=read-only",
  );
  window.history.replaceState(null, "", "/");
});

test("only lists updates for a server that allows reading", async () => {
  window.history.replaceState(null, "", "/linux");
  const reading = { ...linuxHost, limits: { system: "read-only", services: "read-only", docker: "off" } };
  serverAnswers(
    [200, signedIn],
    [200, { hosts: [reading], agentPort }],
    [200, waiting],
    [200, { jobs: [] }],
    [200, { services: [{ unit: "cron.service", description: "Cron", active: "active", sub: "running" }] }],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Updates for media");
  await screen.findByText("3 updates are pending, 1 of them security updates.");
  expect(screen.getByText(/To install updates from here, run/).textContent).toContain("/usr/local/lib/ibramenu-agent/ibramenu-agent allow system=manage on the server, as root.");
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(screen.queryByRole("button", { name: /^Install/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Refresh package lists" })).toBeNull();
  press("Services on media");
  await screen.findByText("No failed services. 1 running.");
  expect(screen.queryByRole("button", { name: "Restart cron" })).toBeNull();
  window.history.replaceState(null, "", "/");
});

test("restarts a service after asking", async () => {
  window.history.replaceState(null, "", "/linux");
  const managed = { ...linuxHost, limits: { system: "off", services: "manage", docker: "off" } };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [managed], agentPort }],
    [200, { services: [{ unit: "cron.service", description: "Cron", active: "active", sub: "running" }] }],
    [202, { ...installJob, id: 8, action: "restart-service", subject: "cron.service" }],
  );
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  expect(screen.queryByRole("button", { name: "Updates for media" })).toBeNull();
  press("Services on media");
  await screen.findByText("No failed services. 1 running.");
  press("Restart cron");
  expect(screen.getByText(/Restart cron on media\?/)).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(3);
  press("Yes, restart");
  await screen.findByText("Restart cron.service");
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/hosts/4/services/cron.service/restart");
  expect(fetch.mock.calls[3]?.[1]?.method).toBe("POST");
  expect(screen.queryByText("Yes, restart")).toBeNull();
  window.history.replaceState(null, "", "/");
});

test("plans a patch run over several servers and starts it", async () => {
  window.history.replaceState(null, "", "/linux");
  const limits = { system: "manage", services: "read-only", docker: "off" };
  const alpha = { ...linuxHost, id: 1, name: "alpha", limits };
  const beta = { ...linuxHost, id: 2, name: "beta", limits };
  const reading = { ...linuxHost, id: 3, name: "gamma" };
  const delta = { ...linuxHost, id: 5, name: "delta", limits };
  const run = {
    id: 1, user: "Ada", state: "running", startedAt: 1_800_000_000,
    steps: [
      { hostId: 1, hostName: "alpha", packages: 3, state: "installing" },
      { hostId: 5, hostName: "delta", packages: 1, state: "waiting" },
    ],
  };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [alpha, beta, reading, delta], agentPort }],
    [200, waiting],
    [200, { updates: [], listsAt: 1 }],
    [502, { error: "This server's agent did not answer in time." }],
    [200, { updates: [{ name: "nginx", current: "1", new: "2" }], listsAt: 1 }],
    [200, { updates: [], listsAt: 1 }],
    [200, { updates: [{ name: "curl", current: "8.5", new: "8.6" }], listsAt: 1 }],
    [202, run],
    [200, { hosts: [alpha, beta, reading, delta], agentPort, patchRun: run }],
  );
  render(<App />);
  await screen.findAllByText("Connected, agent 3.0.0");
  press("Plan a patch run");
  await screen.findByText(/did not answer in time/);
  // Only servers that allow changes to their system are asked.
  expect(fetch.mock.calls.slice(2, 5).map((call) => call[0])).toEqual([
    "/api/v1/hosts/1/updates", "/api/v1/hosts/2/updates", "/api/v1/hosts/5/updates",
  ]);
  expect(screen.queryByLabelText("Patch gamma")).toBeNull();
  // A server without updates, or one that did not answer, cannot be chosen.
  expect((screen.getByLabelText("Patch beta") as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByLabelText("Patch delta") as HTMLInputElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "Patch 1 server" })).toBeTruthy();

  press("Refresh");
  await screen.findByRole("button", { name: "Patch 2 servers" });
  expect(screen.getByLabelText("Patch alpha").closest("label")?.textContent).toContain("alpha: 1 update");
  press("Patch 2 servers");
  expect(screen.getByText(/Install the listed updates on alpha, delta, in this order\?/)).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(8);
  press("Yes, start the patch run");
  await screen.findByText("Installing updates");
  expect(fetch.mock.calls[8]?.[0]).toBe("/api/v1/patch-runs");
  expect(JSON.parse(String(fetch.mock.calls[8]?.[1]?.body))).toEqual({
    servers: [
      { hostId: 1, packages: [{ name: "nginx", version: "2" }] },
      { hostId: 5, packages: [{ name: "curl", version: "8.6" }] },
    ],
  });
  expect(screen.getByRole("status").textContent).toBe("In progress");
  expect(screen.getByText("Waiting for its turn")).toBeTruthy();
  // While a run is under way, no second one is offered.
  expect(screen.queryByRole("button", { name: "Plan a patch run" })).toBeNull();
  expect(screen.getByRole("button", { name: "Stop after this server" })).toBeTruthy();
  window.history.replaceState(null, "", "/");
});

test("shows where a patch run stopped, and stops one when asked", async () => {
  window.history.replaceState(null, "", "/linux");
  const limits = { system: "manage", services: "read-only", docker: "off" };
  const alpha = { ...linuxHost, id: 1, name: "alpha", limits };
  const failedRun = {
    id: 2, user: "Ada", state: "failed", startedAt: 1_800_000_000, finishedAt: 1_800_000_100,
    detail: "Stopped at beta. Health check after the updates: these services have failed since: nginx.service.",
    steps: [
      { hostId: 1, hostName: "alpha", packages: 3, state: "ok", detail: "Updates installed. Its agent answers, and no service has failed since.", rebootRequired: true },
      { hostId: 2, hostName: "beta", packages: 1, state: "failed", detail: "Health check after the updates: these services have failed since: nginx.service." },
      { hostId: 5, hostName: "delta", packages: 2, state: "skipped", detail: "Not touched, because the run stopped at beta." },
    ],
  };
  serverAnswers([200, signedIn], [200, { hosts: [alpha], agentPort, patchRun: failedRun }]);
  render(<App />);
  expect((await screen.findByText("Stopped at a failed check")).className).toBe("bad");
  expect(screen.getByText(/^Stopped at beta\. Health check/)).toBeTruthy();
  expect(screen.getByText("Skipped").className).toBe("");
  expect(screen.getByText("Not touched, because the run stopped at beta.")).toBeTruthy();
  expect(within(screen.getByRole("region", { name: "Patch several servers" })).getByText("Reboot needed")).toBeTruthy();
  // A new run can be planned once the last one has ended.
  expect(screen.getByRole("button", { name: "Plan a patch run" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Stop after this server" })).toBeNull();
  cleanup();

  const running = { ...failedRun, state: "running", detail: "", steps: [{ hostId: 1, hostName: "alpha", packages: 3, state: "checking" }] };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts: [alpha], agentPort, patchRun: running }],
    [200, {}],
    [200, { hosts: [alpha], agentPort, patchRun: { ...running, state: "stopping", detail: "Stopped by Ada." } }],
  );
  render(<App />);
  await screen.findByText("Running health checks");
  press("Stop after this server");
  await screen.findByText("Stopping after the current server");
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/patch-runs/2/stop");
  expect(screen.queryByRole("button", { name: "Stop after this server" })).toBeNull();
  window.history.replaceState(null, "", "/");
});

test("offers no patch run when no server allows changes", async () => {
  window.history.replaceState(null, "", "/linux");
  serverAnswers([200, signedIn], [200, { hosts: [linuxHost], agentPort }]);
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  expect(screen.queryByRole("heading", { name: "Patch several servers" })).toBeNull();
  window.history.replaceState(null, "", "/");
});

test("offers a newer signed agent and says when an update was undone", async () => {
  window.history.replaceState(null, "", "/linux");
  const newer = { version: "3.0.1", way: "button" };
  const managed = { ...linuxHost, limits: { system: "manage", services: "off", docker: "off" }, agentUpdate: newer };
  const undone = "The update to version 3.0.2 on 28 December 2026, 05:23 UTC was undone: the new version did not reach IBRAMENU within 3m0s. Version 3.0.0 runs again.";
  const reading = { ...linuxHost, id: 5, name: "books", agentNote: undone, agentUpdate: { ...newer, way: "policy" } };
  const current = { ...managed, id: 6, name: "current", agentVersion: "3.0.1", agentUpdate: undefined };
  const job = { id: 9, hostId: 4, hostName: "media", user: "Ada", action: "update-agent", state: "queued", startedAt: 1_800_000_000 };
  const fetch = serverAnswers([200, signedIn], [200, { hosts: [managed, reading, current], agentPort }], [202, job]);
  render(<App />);
  await screen.findAllByText("Connected, agent 3.0.0");
  // Only a server that allows changes to its system gets the button.
  expect(screen.getAllByText(/Agent 3\.0\.1 available/)).toHaveLength(2);
  expect(screen.getAllByRole("button", { name: /^Update agent on/ })).toHaveLength(1);
  expect(screen.getByText(/To update from here, set "system" to "manage"/)).toBeTruthy();
  expect(screen.getByText(undone).className).toBe("bad");
  press("Update agent on media");
  await screen.findByText("Waiting for the server");
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/hosts/4/agent/update");
  // The button stays, greyed out, and the change is listed under it.
  expect(screen.getByRole("button", { name: "Update agent on media" }).getAttribute("aria-disabled")).toBe("true");
  expect(screen.getByText("Update agent", { selector: "strong" })).toBeTruthy();
  window.history.replaceState(null, "", "/");
});

test("updates every agent with one button and lists the servers it skips", async () => {
  window.history.replaceState(null, "", "/linux");
  const newer = { version: "3.0.0-preview.2", way: "button" };
  const manage = { system: "manage", services: "off", docker: "off" };
  const alpha = { ...linuxHost, id: 4, name: "alpha", agentVersion: "3.0.0-preview.1", limits: manage, agentUpdate: newer };
  const beta = { ...alpha, id: 5, name: "beta" };
  const locked = { ...linuxHost, id: 6, name: "locked", agentVersion: "3.0.0-preview.1", agentUpdate: { ...newer, way: "policy" } };
  const source = { ...alpha, id: 7, name: "source", agentVersion: "3.0.0-dev", agentUpdate: { ...newer, way: "by-hand" } };
  const away = { ...alpha, id: 8, name: "away", connected: false };
  const hosts = [alpha, beta, locked, source, away];
  const step = (host: typeof alpha, state: string, detail?: string) => ({
    hostId: host.id, hostName: host.name, from: "3.0.0-preview.1", to: "3.0.0-preview.2", state, detail,
  });
  const skipped = [
    { hostId: 6, hostName: "locked", reason: "policy" },
    { hostId: 7, hostName: "source", reason: "by-hand" },
    { hostId: 8, hostName: "away", reason: "offline" },
  ];
  const running = { user: "Ada", state: "running", startedAt: 1_800_000_000, steps: [step(alpha, "updating"), step(beta, "waiting")], skipped };
  const failed = {
    ...running,
    state: "failed",
    detail: "Stopped at alpha. Not started: beta.",
    finishedAt: 1_800_000_100,
    steps: [step(alpha, "failed", "The server didn't come back with agent 3.0.0-preview.2 in time."), step(beta, "skipped")],
  };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { hosts, agentPort }],
    [200, running],
    [200, { hosts, agentPort, agentRun: running }],
    [200, {}],
    [200, { hosts, agentPort, agentRun: failed }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "5 agents are out of date" });
  expect(screen.getByText("Agent 3.0.0-preview.2 is available.")).toBeTruthy();
  // What can't be updated from here is listed with what to do.
  expect(screen.getByText("3 servers are skipped")).toBeTruthy();
  expect(screen.getByText(/on it, as root, or replace the agent by hand/)).toBeTruthy();
  expect(screen.getByText("Its agent is from a code build, so it can't update itself. Replace it once by hand.")).toBeTruthy();
  expect(screen.getByText("Offline. Update it when it's back.")).toBeTruthy();
  expect(screen.getByTestId("replace-command").textContent).toContain("systemctl restart ibramenu-agent");
  // The tile of an agent from a code build has no button.
  expect(screen.getAllByRole("button", { name: /^Update agent on/ })).toHaveLength(2);

  press("Update all agents");
  expect(screen.getByText("Update the agent on 2 servers: alpha, beta?")).toBeTruthy();
  press("Update 2 agents");
  await screen.findByText("In progress");
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/hosts/agent-updates");
  expect(screen.getByText("Waiting for its turn")).toBeTruthy();
  // While the run is under way, the tiles offer no update of their own.
  expect(screen.queryByRole("button", { name: /^Update agent on/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Update all agents" })).toBeNull();

  press("Stop after this server");
  await screen.findByText("Stopped at a failed update");
  expect(fetch.mock.calls[4]?.[0]).toBe("/api/v1/hosts/agent-updates/stop");
  expect(screen.getByText("Stopped at alpha. Not started: beta.")).toBeTruthy();
  expect(screen.getByText("Not started")).toBeTruthy();
  press("Close");
  expect(screen.queryByText("Stopped at a failed update")).toBeNull();
  expect(screen.getByRole("button", { name: "Update all agents" })).toBeTruthy();
  window.history.replaceState(null, "", "/");
});

test("goes back to signing in when the session has ended, and names the page in the tab", async () => {
  // The session is fine when the page opens, and gone when the page asks for its servers.
  serverAnswers([200, signedIn], [401, { error: "Sign in first." }], [200, signedIn], [200, { connections: [] }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  expect(screen.getByRole("status").textContent).toBe("You've been signed out. Sign in again to pick up where you left off.");
  // The tab is named just after the page is drawn, so give it that moment.
  await waitFor(() => expect(document.title).toBe("IBRAMENU"));

  type("Name", "Ada");
  type("Password", "correct horse battery");
  press("Sign in");
  // The same page as before, not the home page.
  await screen.findByRole("heading", { name: "Proxmox servers" });
  await waitFor(() => expect(document.title).toBe("Proxmox · IBRAMENU"));
  expect(window.location.pathname).toBe("/proxmox");
});

test("moves the keyboard to the new page's heading, and offers a way past the menu", async () => {
  serverAnswers([200, signedIn], [200, { connections: [] }], [200, { entries: [] }], [200, { jobs: [] }], [200, { jobs: [] }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Proxmox servers" });
  fireEvent.click(screen.getByRole("link", { name: "Activity" }));
  const heading = await screen.findByRole("heading", { name: "Activity", level: 1 });
  expect(document.activeElement).toBe(heading);
  expect(document.title).toBe("Activity · IBRAMENU");

  fireEvent.click(screen.getByRole("link", { name: "Skip to content" }));
  expect(document.activeElement).toBe(screen.getByRole("main"));
});

test("says so when the person was signed out for doing nothing, and tells the server only about real activity", async () => {
  const headersOf = (call: number) => (fetch.mock.calls[call]?.[1]?.headers ?? {}) as Record<string, string>;
  fireEvent.keyDown(window, { key: "a" });
  const fetch = serverAnswers([200, { ...signedIn, signOutAfter: 5 }], [200, { connections: [] }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Proxmox servers" });
  // What the person did goes with the first request after it, and not with what the page asks next.
  expect(headersOf(0)["X-Ibramenu-Active"]).toBe("1");
  expect(headersOf(1)["X-Ibramenu-Active"]).toBeUndefined();

  // The page is on the screen a moment before it starts to listen with the
  // session's own sign-out time, so the test waits for that too.
  await act(async () => {});
  // Six minutes later the server has ended the session.
  const later = Date.now() + 6 * 60_000;
  const clock = vi.spyOn(Date, "now").mockReturnValue(later);
  await act(async () => {
    window.dispatchEvent(new Event(signedOutEvent));
  });
  clock.mockRestore();
  // A request of the page that was still under way hears the same a moment later.
  await act(async () => {
    window.dispatchEvent(new Event(signedOutEvent));
  });
  expect((await screen.findByRole("status")).textContent).toBe(
    "You were signed out after 5 minutes without activity. Sign in again to pick up where you left off.",
  );
});

test("marks the guest that IBRAMENU runs in, warns before it is shut down, and leaves out what would stop IBRAMENU halfway", async () => {
  const connection = { id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" };
  const own = {
    ...inventory,
    guests: inventory.guests.map((guest) => (guest.id === 201 ? { ...guest, self: true } : guest)),
    storage: inventory.storage.map((place) => ({ ...place, backups: place.name === "backups" })),
  };
  serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [connection] }],
    "GET /proxmox/3/inventory": () => [200, own],
    "GET /proxmox/3/jobs": () => [200, { jobs: [] }],
    "GET /proxmox/3/guests/201/snapshots": () => [200, { snapshots: [{ name: "clean-install", description: "", time: 1790000000, memory: false }] }],
    "GET /proxmox/3/guests/100/snapshots": () => [200, { snapshots: [{ name: "clean-install", description: "", time: 1790000000, memory: false }] }],
    "GET /proxmox/3/guests/201/backups": () => [200, { backups: [] }],
  });
  render(<App />);
  // Only that guest is marked.
  expect(await screen.findByRole("rowheader", { name: /^pihole/ })).toBeTruthy();
  expect(screen.getAllByText("IBRAMENU runs here")).toHaveLength(1);
  expect(screen.getByRole("rowheader", { name: /^pihole/ }).textContent).toContain("IBRAMENU runs here");

  // Each question says what it means for IBRAMENU. Another guest's question doesn't.
  press("Shut down pihole");
  expect(screen.getByText("IBRAMENU runs in this guest. Once it's shut down, you can only start it again from Proxmox.")).toBeTruthy();
  press("Cancel");
  press("Stop pihole");
  expect(screen.getByText("IBRAMENU runs in this guest. Once it's stopped, you can only start it again from Proxmox.")).toBeTruthy();
  press("Cancel");
  press("Restart pihole");
  expect(screen.getByText("IBRAMENU runs in this guest, so it goes offline too until the guest is back.")).toBeTruthy();
  press("Cancel");
  press("Shut down docker");
  expect(screen.queryByText(/IBRAMENU runs in this guest/)).toBeNull();
  press("Cancel");

  // No Roll back for it, and the reason instead. Delete stays.
  press("Snapshots of pihole");
  expect(await screen.findByRole("button", { name: "Delete clean-install" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Roll back to clean-install" })).toBeNull();
  expect(screen.getByText(/so it can't roll it back/)).toBeTruthy();
  press("Snapshots of docker");
  expect(await screen.findByRole("button", { name: "Roll back to clean-install" })).toBeTruthy();
  expect(screen.queryByText(/so it can't roll it back/)).toBeNull();

  // A backup of it is only offered while it keeps running.
  press("Backups of pihole");
  await screen.findByLabelText("Backup mode");
  const modes = Array.from(screen.getByLabelText("Backup mode").querySelectorAll("option")).map((option) => option.textContent);
  expect(modes).toEqual(["Snapshot (keeps running)"]);
  expect(screen.getByText(/only Snapshot is offered/)).toBeTruthy();
});
