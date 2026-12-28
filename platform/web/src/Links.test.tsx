import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

const gib = 1024 ** 3;
const facts = {
  hostname: "docker", os: "Debian GNU/Linux 13 (trixie)", kernel: "6.12.0", arch: "amd64", virtualization: "kvm",
  uptimeSeconds: 3600, cpus: 2, load1: 0.1, memoryTotal: 2 * gib, memoryUsed: gib, diskTotal: 100 * gib, diskUsed: 10 * gib,
};
const limits = { system: "read-only", services: "off", docker: "off" };
const guest = (id: number, name: string, more: object) => ({
  id, name, kind: "vm", node: "pve1", status: "running", template: false, cpu: 0.1, cpus: 2, memory: gib, maxMemory: 2 * gib, uptime: 3600,
  noBackup: false, ...more,
});
const answers: Record<string, [number, object]> = {
  "GET /session": [200, { state: "signed-in", name: "Ada", version: "1.2.3" }],
  "GET /proxmox": [200, { connections: [{ id: 1, address: "https://pve.example:8006", tokenId: "ibramenu@pve!read", fingerprint: "AA", version: "9.0.3" }] }],
  "GET /proxmox/1/inventory": [200, {
    nodes: [], storage: [], backupJobs: [],
    guests: [guest(100, "docker", { hostId: 4, hostName: "docker" }), guest(101, "files", { hostId: 5, hostName: "nas" }), guest(102, "plain", {})],
  }],
  "GET /hosts": [200, {
    hosts: [
      { id: 4, name: "docker", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits, facts, guest: { connectionId: 1, node: "pve1", id: 100, kind: "vm", name: "docker" } },
      { id: 5, name: "nas", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits, facts: { ...facts, hostname: "nas", virtualization: "lxc" }, guest: { connectionId: 1, node: "pve1", id: 101, kind: "container", name: "files" } },
      { id: 6, name: "laptop", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits, facts: { ...facts, hostname: "laptop", virtualization: "" } },
    ],
  }],
  "GET /hosts/4/jobs": [200, { jobs: [] }],
  "GET /hosts/5/jobs": [200, { jobs: [] }],
  "GET /hosts/6/jobs": [200, { jobs: [] }],
};

test("a guest names its Linux server, and the server names its guest", async () => {
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    const next = answers[`${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`];
    if (!next) throw new TypeError(`no answer for ${path}`);
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  }));
  render(<App />);

  // On the Proxmox page, two of the three guests are Linux servers.
  expect(await screen.findByRole("link", { name: "Linux server" })).toBeTruthy();
  expect(screen.getAllByRole("link", { name: /^Linux server( |$)/ })).toHaveLength(2);
  fireEvent.click(screen.getByRole("link", { name: "Linux server nas" }));
  expect(window.location.pathname).toBe("/linux");

  // On the Linux page, the same two say which guest they are.
  expect(await screen.findByText(/This is VM 100 on Proxmox node pve1\./)).toBeTruthy();
  expect(screen.getByText(/This is container 101 \(files\) on Proxmox node pve1\./)).toBeTruthy();
  const back = screen.getAllByRole("link", { name: "Show it in Proxmox" });
  expect(back).toHaveLength(2);
  fireEvent.click(back[0]!);
  expect(window.location.pathname).toBe("/");
  expect(await screen.findByRole("rowheader", { name: "docker" })).toBeTruthy();
});
