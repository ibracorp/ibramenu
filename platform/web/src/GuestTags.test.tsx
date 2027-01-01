import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { inProxmox } from "./InventoryView";

beforeEach(() => window.history.replaceState(null, "", "/proxmox"));

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

const gib = 1024 ** 3;
const guest = (id: number, name: string, more: object) => ({
  id, name, kind: "vm", node: "pve1", status: "running", template: false, cpu: 0.1, cpus: 2, memory: gib, maxMemory: 2 * gib, uptime: 3600,
  noBackup: false, ...more,
});
const node = { name: "pve1", online: true, cpu: 0.07, cpus: 8, memory: 12 * gib, maxMemory: 32 * gib, uptime: 86400 };

function serve(guests: object[]) {
  const answers: Record<string, object> = {
    "/session": { state: "signed-in", name: "Ada", version: "1.2.3" },
    "/proxmox": { connections: [{ id: 1, address: "https://pve.example:8006", tokenId: "ibramenu@pve!read", fingerprint: "AA", version: "9.0.3" }] },
    "/proxmox/1/inventory": { nodes: [node], storage: [], backupJobs: [], guests },
  };
  vi.stubGlobal("fetch", vi.fn(async (path: string) => {
    const next = answers[path.replace("/api/v1", "")];
    if (!next) throw new TypeError(`no answer for ${path}`);
    return new Response(JSON.stringify(next), { status: 200 });
  }));
}

const names = () =>
  Array.from(screen.getByRole("region", { name: "Virtual machines and containers" }).querySelectorAll("tbody th")).map(
    (cell) => cell.firstChild?.textContent,
  );

test("guests show their Proxmox tags, and a tag filters the table", async () => {
  serve([
    guest(100, "web", { tags: ["apps", "prod"] }),
    guest(101, "media", { tags: ["apps"] }),
    guest(200, "dns", { kind: "container", tags: ["network", "prod"] }),
    guest(300, "plain", {}),
  ]);
  render(<App />);
  const web = await screen.findByRole("rowheader", { name: /^web/ });
  expect(within(web).getAllByRole("button").map((tag) => tag.textContent)).toEqual(["apps", "prod"]);
  expect(within(screen.getByRole("rowheader", { name: "plain" })).queryByRole("button")).toBeNull();

  // The choice above the table lists every tag once.
  const choice = screen.getByRole("combobox", { name: "Tag" }) as HTMLSelectElement;
  expect(Array.from(choice.options).map((option) => option.textContent)).toEqual(["Any tag", "apps", "network", "prod"]);
  fireEvent.change(choice, { target: { value: "prod" } });
  expect(names()).toEqual(["web", "dns"]);
  expect(screen.getByText("Showing 2 of 4")).toBeTruthy();

  // Pressing a tag in a row chooses it, and pressing it again shows everything.
  fireEvent.click(within(screen.getByRole("rowheader", { name: /^dns/ })).getByRole("button", { name: "Tag network" }));
  expect(names()).toEqual(["dns"]);
  expect(choice.value).toBe("network");
  const pressed = within(screen.getByRole("rowheader", { name: /^dns/ })).getByRole("button", { name: "Tag network" });
  expect(pressed.getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(pressed);
  expect(names()).toEqual(["web", "media", "dns", "plain"]);

  // The search finds tags too, and "Clear the search" also clears the tag.
  const box = screen.getByRole("searchbox", { name: "Search by name, ID, node or tag" });
  fireEvent.change(box, { target: { value: "apps" } });
  expect(names()).toEqual(["web", "media"]);
  fireEvent.change(choice, { target: { value: "network" } });
  expect(screen.getByText(/No virtual machines or containers match/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Clear the search" }));
  expect(names()).toEqual(["web", "media", "dns", "plain"]);
});

test("without tags there is no tag choice", async () => {
  serve([guest(100, "web", {})]);
  render(<App />);
  await screen.findByRole("rowheader", { name: "web" });
  expect(screen.queryByRole("combobox", { name: "Tag" })).toBeNull();
  expect(screen.getByRole("searchbox", { name: "Search by name, ID or node" })).toBeTruthy();
});

test("guests and nodes link to their page in Proxmox", async () => {
  serve([guest(100, "web", {}), guest(200, "dns", { kind: "container" }), guest(201, "", { kind: "container" })]);
  render(<App />);
  const vm = (await screen.findByRole("link", { name: "Open web (100) in Proxmox" })) as HTMLAnchorElement;
  expect(vm.getAttribute("href")).toBe("https://pve.example:8006/#v1:0:=qemu%2F100:4::::::");
  expect(vm.target).toBe("_blank");
  expect(vm.rel).toBe("noreferrer");
  expect(vm.textContent).toBe("100");
  expect(screen.getByRole("link", { name: "Open dns (200) in Proxmox" }).getAttribute("href")).toBe(
    "https://pve.example:8006/#v1:0:=lxc%2F200:4::::::",
  );
  expect(screen.getByRole("link", { name: "Open 201 in Proxmox" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "pve1" }).getAttribute("href")).toBe("https://pve.example:8006/#v1:0:=node%2Fpve1:4::::::");
});

test("a name from Proxmox can't change where the link goes", () => {
  expect(inProxmox("https://pve.example:8006", "node", "a/b:c#d")).toBe("https://pve.example:8006/#v1:0:=node%2Fa%2Fb%3Ac%23d:4::::::");
});
