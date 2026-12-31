import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { forgetSearch } from "./Search";
import { fixedEntries, results, type Found } from "./searchIndex";

afterEach(() => {
  cleanup();
  forgetSearch();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

const gib = 2 ** 30;
const guest = (id: number, name: string, kind: string, status: string, more: object = {}) => ({
  id, name, kind, node: "pve1", status, template: false, cpu: 0.1, cpus: 2, memory: gib, maxMemory: 2 * gib, uptime: 60, noBackup: false, ...more,
});
const inventory = {
  nodes: [{ name: "pve1", online: true, cpu: 0.07, cpus: 8, memory: 12 * gib, maxMemory: 32 * gib, uptime: 86400 }],
  guests: [guest(105, "plex", "vm", "running"), guest(106, "media", "vm", "running", { hostId: 4, hostName: "media" }), guest(201, "pihole", "container", "stopped")],
  storage: [],
  backupJobs: [],
};
const limits = { system: "manage", services: "read-only", docker: "manage" };
const host = { id: 4, name: "media", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits };
const container = (id: string, name: string) => ({ id, name, image: `example/${name}:1`, state: "running", status: "Up 3 hours", created: 1798000000 });
const docker = {
  facts: { installed: true, running: true, version: "27.3.1", compose: "2.29.7", containers: 2, containersRunning: 2, images: 2 },
  containers: [container("aaa", "sonarr"), container("bbb", "radarr")],
};
const app = (id: string, name: string) => ({
  id, name, summary: `${name} does its work.`, category: "media", maintainers: [], architectures: ["amd64"], recipe: "r", images: [], inputs: [], storage: [], access: [], hasWeb: true,
});
const installed = { id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/sonarr", containers: 1, running: 1, address: "http://192.0.2.22:8989/" };

/** Answers by route, and notes what was asked. */
function site(role = "admin", more: Record<string, [number, object]> = {}) {
  const asked: string[] = [];
  const routes: Record<string, [number, object]> = {
    "GET /session": [200, { state: "signed-in", name: "Ada", version: "1.2.3", role }],
    "GET /overview": [200, { at: 1798430000, linux: [], proxmox: [] }],
    "GET /proxmox": [200, { connections: [{ id: 1, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "a@pve!c", version: "9.1.4" }] }],
    "GET /proxmox/1/inventory": [200, inventory],
    "GET /proxmox/1/jobs": [200, { jobs: [] }],
    "GET /hosts": [200, { hosts: [host] }],
    "GET /hosts/4/jobs": [200, { jobs: [] }],
    "GET /hosts/4/docker": [200, docker],
    "GET /hosts/4/apps": [200, { apps: [installed], outdated: [], access: [], folders: [] }],
    "GET /hosts/4/apps/progress": [200, { running: false, steps: [] }],
    "GET /catalogue": [200, { apps: [app("sonarr", "Sonarr"), app("plex", "Plex")] }],
    ...more,
  };
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    const route = `${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`;
    asked.push(route);
    const next = routes[route];
    if (!next) throw new TypeError(`no answer for ${route}`);
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  }));
  return asked;
}

/** Opens the search with Ctrl+K and waits until everything has been read. */
async function openSearch() {
  await screen.findByRole("navigation", { name: "Pages" });
  await act(async () => {});
  fireEvent.keyDown(window, { key: "k", ctrlKey: true });
  const box = await screen.findByRole("combobox", { name: "Search everything" });
  await waitFor(() => expect(screen.queryByText("Looking through your servers…")).toBeNull());
  return box;
}
const typeIn = (box: HTMLElement, value: string) => fireEvent.change(box, { target: { value } });
const options = () => screen.getAllByRole("option").map((option) => option.querySelector(".search-title")?.textContent);

test("Ctrl+K opens the search with the common actions and every page, and Escape closes it", async () => {
  site();
  render(<App />);
  const box = await openSearch();
  expect(document.activeElement).toBe(box);
  expect(options()).toEqual([
    "Create a VM or container", "Install an app", "Add a Linux server",
    "Home", "Proxmox servers", "Create", "Backup Server", "Linux servers", "Apps", "Maintenance", "Activity", "Account", "Alerts", "Backup", "Help",
  ]);
  fireEvent.keyDown(box, { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();
  // The button in the bar opens it too, and "/" does unless something is being typed.
  fireEvent.click(screen.getByRole("button", { name: "Search" }));
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Close" }));
  fireEvent.keyDown(document.body, { key: "/" });
  expect(screen.getByRole("dialog", { name: "Search" })).toBeTruthy();
});

test("finds guests, servers, containers and apps, and opens the list with the container found", async () => {
  site();
  render(<App />);
  const box = await openSearch();
  typeIn(box, "plex");
  expect(options()).toEqual(["plex", "Plex", "Backups of plex", "Restart plex", "Shut down plex", "Snapshots of plex"]);
  expect(screen.getByRole("option", { name: /^plex/ }).textContent).toContain("VM 105 on pve1");

  typeIn(box, "media");
  // A guest that is also a Linux server is rebooted from the server, so it is offered once.
  expect(options()).toContain("Reboot media");
  expect(options()).not.toContain("Restart media");

  typeIn(box, "sonarr");
  expect(options()).toEqual(["sonarr", "Sonarr", "Sonarr", "Open Sonarr"]);
  fireEvent.keyDown(box, { key: "Enter" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(window.location.pathname).toBe("/linux/4/docker");
  const found = await screen.findByRole("searchbox", { name: "Search by name, image or project" });
  expect((found as HTMLInputElement).value).toBe("sonarr");
  expect(screen.getByText("Showing 1 of 2")).toBeTruthy();
});

test("the arrows move through the results, and an app opens the catalogue on it", async () => {
  site();
  render(<App />);
  const box = await openSearch();
  typeIn(box, "plex");
  fireEvent.keyDown(box, { key: "ArrowDown" });
  expect(screen.getByRole("option", { selected: true }).textContent).toContain("Plex does its work.");
  fireEvent.keyDown(box, { key: "ArrowUp" });
  fireEvent.keyDown(box, { key: "ArrowUp" });
  expect(screen.getByRole("option", { selected: true }).textContent).toContain("Snapshots of plex");
  fireEvent.click(screen.getByRole("option", { name: /Plex does its work/ }));
  expect(window.location.pathname).toBe("/apps");
  expect(((await screen.findByLabelText("Search apps")) as HTMLInputElement).value).toBe("Plex");
});

test("a reboot or a restart from the search only asks the page's question", async () => {
  const asked = site();
  render(<App />);
  let box = await openSearch();
  typeIn(box, "reboot media");
  expect(options()).toEqual(["Reboot media"]);
  fireEvent.keyDown(box, { key: "Enter" });
  expect(window.location.pathname).toBe("/linux/4/reboot");
  expect(await screen.findByText("Reboot media?")).toBeTruthy();

  box = await openSearch();
  typeIn(box, "shut down plex");
  fireEvent.keyDown(box, { key: "Enter" });
  expect(window.location.pathname).toBe("/proxmox/1/105/shutdown");
  expect(await screen.findByText("Shut down plex (105)?")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(window.location.pathname).toBe("/proxmox/1/105");
  // Nothing was asked of a server but to read.
  expect(asked.filter((route) => !route.startsWith("GET "))).toEqual([]);
});

test("a viewer finds things, but no action that changes a server and no page for administrators", async () => {
  site("viewer");
  render(<App />);
  const box = await openSearch();
  expect(options()).toEqual(["Home", "Proxmox servers", "Backup Server", "Linux servers", "Apps", "Maintenance", "Activity", "Account", "Alerts", "Backup", "Help"]);
  typeIn(box, "plex");
  expect(options()).toEqual(["plex", "Plex", "Backups of plex", "Snapshots of plex"]);
  typeIn(box, "reboot");
  expect(screen.queryAllByRole("option")).toEqual([]);
  expect(screen.getByText('Nothing matches "reboot".')).toBeTruthy();
});

test("a server that doesn't answer is named, and the rest is still found", async () => {
  site("admin", { "GET /hosts/4/docker": [502, { error: "Couldn't reach the agent." }] });
  render(<App />);
  const box = await openSearch();
  expect(screen.getByText("Couldn't read media, so some results may be missing.")).toBeTruthy();
  typeIn(box, "pihole");
  expect(options()).toEqual(["pihole", "Backups of pihole", "Snapshots of pihole"]);
});

test("the best match comes first, and each group shows six at most", () => {
  const entry = (group: Found["group"], title: string, more: Partial<Found> = {}): Found => ({ key: `${group} ${title}`, group, title, to: "/", ...more });
  const many = Array.from({ length: 9 }, (_, index) => entry("containers", `web-${index + 1}`));
  const all = [...many, entry("guests", "web"), entry("apps", "Homarr", { detail: "A start page for the web." })];
  const found = results(all, "web");
  expect(found.map((one) => one.group)).toEqual(["guests", "containers", "apps"]);
  expect(found[1]?.entries.map((one) => one.title)).toEqual(["web-1", "web-2", "web-3", "web-4", "web-5", "web-6"]);
  // Every word must be found, in the name or in what is said about it.
  expect(results(all, "start web").flatMap((one) => one.entries.map((item) => item.title))).toEqual(["Homarr"]);
  expect(fixedEntries([], "operator").map((one) => one.title)).toEqual(["Change your password", "Set up two-factor sign-in", "Report a problem or send feedback", "Sign out"]);
});

test("the filter and the sorting of a table are still there after a look at another page", async () => {
  window.history.replaceState(null, "", "/proxmox");
  site();
  render(<App />);
  await screen.findByRole("rowheader", { name: "plex" });
  const names = () => Array.from(screen.getByRole("region", { name: "Virtual machines and containers" }).querySelectorAll("tbody th")).map((cell) => cell.textContent);
  fireEvent.click(screen.getByRole("button", { name: "VMs (2)" }));
  fireEvent.click(screen.getByRole("button", { name: "Name" }));
  expect(names()).toEqual(["media", "plex"]);
  await act(async () => {});
  fireEvent.click(within(screen.getByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Home" }));
  await screen.findByRole("heading", { name: "Home" });
  fireEvent.click(within(screen.getByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Proxmox" }));
  await screen.findByRole("rowheader", { name: "plex" });
  expect(names()).toEqual(["media", "plex"]);
  expect(screen.getByRole("button", { name: "VMs (2)" }).getAttribute("aria-pressed")).toBe("true");

  // The search leads to one guest, which is shown whatever was chosen before.
  const box = await openSearch();
  typeIn(box, "pihole");
  fireEvent.keyDown(box, { key: "Enter" });
  expect(window.location.pathname).toBe("/proxmox/1/201");
  expect((await screen.findByRole("rowheader", { name: "pihole" })).closest("tr")?.className).toBe("target");
});
