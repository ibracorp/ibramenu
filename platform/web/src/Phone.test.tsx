import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App, sections } from "./App";
import { numberAt, parts } from "./address";
import { labelTable } from "./phoneTables";

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

/** Lets the server answer each address with what is listed for it. */
function serverAt(answers: Record<string, [code: number, body: object]>) {
  const fetch = vi.fn(async (path: string, options?: RequestInit) => {
    const next = answers[`${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`];
    if (!next) throw new TypeError(`no answer for ${path}`);
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };
const limits = { system: "off", services: "off", docker: "read-only" };
const host = (id: number, name: string) => ({ id, name, connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits });
const docker = { facts: { installed: true, running: true, version: "27.3.1", storageDriver: "overlay2", compose: "2.29.7", containers: 0, containersRunning: 0, images: 0 }, containers: [] };
const linux: Record<string, [number, object]> = {
  "GET /session": [200, signedIn],
  "GET /hosts": [200, { hosts: [host(4, "media"), host(9, "web")] }],
  "GET /hosts/4/jobs": [200, { jobs: [] }],
  "GET /hosts/9/jobs": [200, { jobs: [] }],
  "GET /hosts/9/docker": [200, docker],
};

test("the menu has seven entries, and pages that belong together are tabs of one entry", async () => {
  window.history.replaceState(null, "", "/alerts");
  serverAt({ "GET /session": [200, signedIn], "GET /alerts": [200, { channels: [], kinds: [] }] });
  render(<App />);
  const menu = within(await screen.findByRole("navigation", { name: "Pages" }));
  expect(menu.getAllByRole("link").map((link) => link.textContent)).toEqual([
    "Home", "Proxmox", "Linux servers", "Apps", "Maintenance", "Activity", "Settings",
  ]);
  // Alerts belongs to Settings, which is marked, and its tabs lead to the other pages of it.
  expect(menu.getByRole("link", { name: "Settings" }).getAttribute("aria-current")).toBe("page");
  const tabs = within(screen.getByRole("navigation", { name: "Settings" }));
  expect(tabs.getAllByRole("link").map((link) => link.textContent)).toEqual(["Account", "Alerts", "Backup", "Help"]);
  expect(tabs.getByRole("link", { name: "Alerts" }).getAttribute("aria-current")).toBe("page");
  // A page without others beside it has no tabs. The page starts listening for a change of
  // address just after it is drawn, so let that happen before the click: a test is faster than a person.
  await act(async () => {});
  fireEvent.click(menu.getByRole("link", { name: "Apps" }));
  expect(window.location.pathname).toBe("/apps");
  // The page is drawn again when the address changes, which can take a moment on a busy machine.
  await waitFor(() => expect(screen.queryByRole("navigation", { name: "Settings" })).toBeNull());
  expect(screen.getAllByRole("navigation")).toHaveLength(1);
});

test("every page is in the menu once, and a phone's bar keeps four entries beside More", () => {
  const pages = sections.flatMap((entry) => entry.tabs?.map((tab) => tab.to) ?? [entry.to]);
  expect(new Set(pages).size).toBe(pages.length);
  expect(pages.toSorted()).toEqual(
    ["/", "/account", "/activity", "/alerts", "/apps", "/backup", "/backup-server", "/create", "/help", "/linux", "/maintenance", "/proxmox"].toSorted(),
  );
  expect(sections.filter((entry) => !entry.more)).toHaveLength(4);
});

test("More opens the rest of the menu on a phone, and closes when a page is chosen or Escape is pressed", async () => {
  serverAt({ "GET /session": [200, signedIn], "GET /overview": [200, { at: 1798430000, linux: [], proxmox: [] }], "GET /activity/jobs": [200, { jobs: [], more: false }], "GET /activity/audit": [200, { entries: [], more: false }], "GET /hosts/jobs": [200, { jobs: [], more: false }] });
  render(<App />);
  const more = await screen.findByRole("button", { name: "More" });
  expect(more.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(more);
  expect(more.getAttribute("aria-expanded")).toBe("true");
  fireEvent.keyDown(window, { key: "Escape" });
  expect(more.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(more);
  fireEvent.click(screen.getByRole("link", { name: "Activity" }));
  expect(window.location.pathname).toBe("/activity");
  expect(more.getAttribute("aria-expanded")).toBe("false");
  // The button is marked while the page on the screen is one of those behind it.
  expect(more.classList.contains("current")).toBe(true);
});

test("an address names a Linux server and what is open for it", async () => {
  window.history.replaceState(null, "", "/linux/9/docker");
  serverAt(linux);
  render(<App />);
  // The Docker panel of web is open without a click, and web is the marked card.
  expect(await screen.findByText(/Docker 27.3.1, Compose 2.29.7/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "Docker on web" }).getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByRole("button", { name: "Docker on media" }).getAttribute("aria-expanded")).toBe("false");
  expect(screen.getByText("web").closest("li")?.classList.contains("target")).toBe(true);
  expect(screen.getByText("media").closest("li")?.classList.contains("target")).toBe(false);
  expect(screen.getByRole("link", { name: "Linux servers" }).getAttribute("aria-current")).toBe("page");

  // Closing and opening panels keeps the address in step, without adding steps for Back.
  const steps = window.history.length;
  press("Docker on web");
  expect(window.location.pathname).toBe("/linux/9");
  press("Docker on web");
  expect(window.location.pathname).toBe("/linux/9/docker");
  expect(window.history.length).toBe(steps);
});

test("an address that names no server shows the page as usual", async () => {
  window.history.replaceState(null, "", "/linux/77/docker");
  serverAt(linux);
  render(<App />);
  expect(await screen.findByRole("button", { name: "Docker on web" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Docker on web" }).getAttribute("aria-expanded")).toBe("false");
  expect(document.querySelector(".target")).toBeNull();
});

test("reads the parts of an address", () => {
  expect(parts("/linux/3/docker")).toEqual(["linux", "3", "docker"]);
  expect(parts("/")).toEqual([]);
  expect(numberAt("/linux/3/docker", 1)).toBe(3);
  expect(numberAt("/linux/3/docker", 2)).toBeUndefined();
  expect(numberAt("/linux/03", 1)).toBeUndefined();
  expect(numberAt("/linux/-3", 1)).toBeUndefined();
  expect(numberAt("/linux", 1)).toBeUndefined();
});

test("every cell of a table is labelled with its column, for the cards a phone shows", () => {
  document.body.innerHTML = `
    <table>
      <thead><tr><th>ID</th><th>Name</th><th>Status</th><th><span class="hidden">Actions</span></th></tr></thead>
      <tbody>
        <tr><td>100</td><th scope="row">web</th><td>Running</td><td><button>Stop</button></td></tr>
        <tr><td colspan="4">Nothing else.</td></tr>
      </tbody>
    </table>
    <table><tbody><tr><th>Image</th><td>nginx</td></tr></tbody></table>`;
  const [guests, facts] = Array.from(document.querySelectorAll("table"));
  labelTable(guests!);
  labelTable(facts!);
  const labels = Array.from(guests!.querySelectorAll("tbody tr:first-child > *")).map((cell) => cell.getAttribute("data-label"));
  // The row's own name needs no label, and a heading that only screen readers hear still names its cells.
  expect(labels).toEqual(["ID", null, "Status", "Actions"]);
  // A cell across the whole table and a table without headings are left alone.
  expect(guests!.querySelector("td[colspan]")?.hasAttribute("data-label")).toBe(false);
  expect(facts!.querySelector("td")?.hasAttribute("data-label")).toBe(false);
  document.body.innerHTML = "";
});
