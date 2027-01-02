import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi, beforeEach } from "vitest";
import { App } from "./App";
import { snapshotName } from "./PatchRunPanel";

// The home page is at "/". These tests are about the Proxmox page, unless one goes elsewhere.
beforeEach(() => window.history.replaceState(null, "", "/proxmox"));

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
  // The link leads to that server, not only to the page.
  expect(window.location.pathname).toBe("/linux/5");

  // On the Linux page, the same two say which guest they are.
  expect(await screen.findByRole("link", { name: "Proxmox VM 100" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "Proxmox container 101 (files)" })).toBeTruthy();
  const back = screen.getAllByRole("link", { name: /^Proxmox (VM|container) / });
  expect(back).toHaveLength(2);
  fireEvent.click(back[0]!);
  expect(window.location.pathname).toMatch(/^\/proxmox\/1\/10[01]$/);
  expect(await screen.findByRole("rowheader", { name: "docker" })).toBeTruthy();
});

test("a patch run shows each guest's last backup and can take snapshots first", async () => {
  window.history.replaceState(null, "", "/linux");
  const manage = { system: "manage", services: "off", docker: "off" };
  const [docker, nas, laptop] = (answers["GET /hosts"]![1] as { hosts: object[] }).hosts.map((host) => ({ ...host, limits: manage }));
  const update = { updates: [{ name: "curl", current: "8.5", new: "8.6" }], listsAt: 1 };
  const now = Math.floor(Date.now() / 1000);
  const snapshot = (id: number, state: string, detail?: string) => ({
    id, user: "Ada", action: "snapshot", guestId: 100, guestName: "docker", state, detail, startedAt: now,
  });
  const run = { id: 1, user: "Ada", state: "running", startedAt: now, steps: [{ hostId: 4, hostName: "docker", packages: 1, state: "installing" }] };
  let hosts: object = { hosts: [docker, nas, laptop] };
  let files: [number, object] = [200, snapshot(8, "failed", "snapshot feature is not available")];
  const asked: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    const route = `${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`;
    asked.push(route);
    const routes: Record<string, [number, object]> = {
      ...answers,
      "GET /hosts": [200, hosts],
      "GET /hosts/4/updates": [200, update],
      "GET /hosts/5/updates": [200, update],
      "GET /hosts/6/updates": [200, update],
      "GET /proxmox/1/guests/100/backups": [200, { backups: [{ storage: "b", time: now - 3600, size: 1, notes: "", protected: false }] }],
      "GET /proxmox/1/guests/101/backups": [200, { backups: [{ storage: "b", time: now - 3 * 86400, size: 1, notes: "", protected: false }] }],
      "POST /proxmox/1/guests/100/actions": [200, snapshot(7, "running")],
      "POST /proxmox/1/guests/101/actions": files,
      "GET /proxmox/1/jobs": [200, { jobs: [snapshot(7, "ok")] }],
      "POST /patch-runs": [202, run],
    };
    const next = routes[route];
    if (!next) throw new TypeError(`no answer for ${route}`);
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  }));
  render(<App />);
  await screen.findAllByText("Connected, agent 3.0.0");
  fireEvent.click(screen.getByRole("button", { name: "Plan a patch run" }));
  await screen.findByRole("button", { name: "Patch 3 servers" });

  // A fresh backup is only mentioned, an old one is pointed out, and the laptop is no guest.
  expect(screen.getByText(/^Proxmox VM 100 last backed up .*\.$/).className).toBe("muted");
  expect(screen.getByText(/^Proxmox container 101 last backed up .*, more than a day ago\.$/).className).toBe("bad");
  expect(asked.filter((route) => route.endsWith("/backups"))).toHaveLength(2);

  fireEvent.click(screen.getByRole("button", { name: "Patch 3 servers" }));
  const offer = screen.getByLabelText(/Take a snapshot of docker, nas in Proxmox first/) as HTMLInputElement;
  expect(offer.checked).toBe(false);
  fireEvent.click(offer);

  // A snapshot that fails keeps the patch run from starting.
  fireEvent.click(screen.getByRole("button", { name: "Yes, start the patch run" }));
  expect(await screen.findByText("Taking a snapshot of docker…")).toBeTruthy();
  expect((await screen.findByRole("alert", undefined, { timeout: 3000 })).textContent).toBe(
    "The snapshot of nas failed: snapshot feature is not available. The patch run wasn't started.",
  );
  expect(asked).not.toContain("POST /patch-runs");

  // With both snapshots taken, it starts.
  files = [200, snapshot(9, "ok")];
  hosts = { hosts: [docker, nas, laptop], patchRun: run };
  fireEvent.click(screen.getByRole("button", { name: "Yes, start the patch run" }));
  expect(await screen.findByText("Installing updates", undefined, { timeout: 3000 })).toBeTruthy();
  expect(asked.filter((route) => route === "POST /patch-runs")).toHaveLength(1);
  // The snapshot that succeeded the first time was not taken twice.
  expect(asked.filter((route) => route === "POST /proxmox/1/guests/100/actions")).toHaveLength(1);
});

test("the name of a snapshot before a patch run", () => {
  expect(snapshotName(new Date(2026, 11, 28, 8, 5))).toBe("patch-20261228-0805");
});

test("the Activity page lists the changes on Linux servers and their containers", async () => {
  window.history.replaceState(null, "", "/activity");
  const change = (id: number, more: object) => ({ id, hostId: 4, hostName: "media", user: "Ada", state: "ok", startedAt: 1_800_000_000 + id, ...more });
  const asked: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string) => {
    asked.push(path.replace("/api/v1", ""));
    const routes: Record<string, object> = {
      "/session": answers["GET /session"]![1],
      "/activity/jobs": {
        jobs: [], more: false, moreHostJobs: true,
        hostJobs: [
          change(9, { action: "docker-project-update", subject: "demo", state: "failed", detail: "The image was not found." }),
          change(8, { action: "install-updates", subject: "3 packages", rebootRequired: true }),
        ],
      },
      "/activity/audit": { entries: [], more: false },
      "/activity/host-jobs?before=8": { jobs: [change(7, { action: "docker-restart", subject: "web", state: "running" })], more: false },
    };
    const next = routes[path.replace("/api/v1", "")];
    if (!next) throw new TypeError(`no answer for ${path}`);
    return new Response(JSON.stringify(next), { status: 200 });
  }));
  render(<App />);
  expect(await screen.findByRole("heading", { name: "Linux servers and Docker" })).toBeTruthy();
  expect(screen.getByText("Update images in demo")).toBeTruthy();
  expect(screen.getByText("Failed: The image was not found.").className).toContain("bad");
  expect(screen.getByText("Done. The server needs a reboot.")).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "Show older changes" }));
  expect(await screen.findByText("Restart container web")).toBeTruthy();
  expect(screen.getByText("In progress")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Show older changes" })).toBeNull();
  expect(asked).toContain("/activity/host-jobs?before=8");
});

test("a server that claims another guest asks an administrator, and Home says so", async () => {
  const asking = {
    id: 5, name: "nas", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits, facts: { ...facts, hostname: "nas" },
    guestQuestion: {
      was: { connectionId: 1, node: "", id: 101, kind: "", name: "files" },
      candidates: [{ connectionId: 1, node: "pve1", id: 100, kind: "vm", name: "docker", server: "docker" }],
    },
  };
  const linked = { ...asking, guestQuestion: undefined, guest: { connectionId: 1, node: "pve1", id: 100, kind: "vm", name: "docker" } };
  let hosts: object[] = [asking];
  const sent: string[] = [];
  const role = { current: "admin" };
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    const key = `${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`;
    if (key === "GET /session") return new Response(JSON.stringify({ state: "signed-in", name: "Ada", version: "1.2.3", role: role.current }));
    if (key === "GET /hosts") return new Response(JSON.stringify({ hosts }));
    if (key === "GET /overview") return new Response(JSON.stringify({
      at: 1798430000, proxmox: [], guestQuestions: ["nas"],
      linux: [{ id: 5, name: "nas", connected: true, lastSeen: 1798430000, level: "ok", disk: 0.4, updates: 0, security: 0, failedServices: 0, containers: 0, troubled: 0, issues: [] }],
    }));
    if (key === "POST /hosts/5/guest-link" || key === "DELETE /hosts/5/guest-link") {
      sent.push(`${key} ${options?.body ?? ""}`.trim());
      hosts = key.startsWith("POST") ? [linked] : [asking];
      return new Response("{}");
    }
    return new Response(JSON.stringify({ jobs: [], connections: [] }));
  }));

  window.history.replaceState(null, "", "/");
  render(<App />);
  const onHome = await screen.findByRole("link", { name: "Answer on Linux servers" });
  expect(onHome.parentElement?.textContent).toContain(
    "nas has a network address of a guest that IBRAMENU didn't link it to. Nothing is done to a guest for that server until an administrator confirms it.",
  );
  await act(async () => {});
  fireEvent.click(onHome);

  const question = await screen.findByRole("group", { name: "Which Proxmox guest is nas?" });
  expect(question.textContent).toContain("It was linked to guest 101 (files) and no longer has that guest's network address.");
  expect(question.textContent).toContain("Proxmox VM 100 (docker) on node pve1, linked to docker now");
  expect(question.textContent).toContain("A yes takes the guest away from the other server.");
  await act(async () => {});
  fireEvent.click(screen.getByRole("button", { name: "Yes, nas is VM 100 (docker)" }));
  expect(await screen.findByRole("link", { name: "Proxmox VM 100 (docker)" })).toBeTruthy();
  expect(screen.queryByRole("group", { name: "Which Proxmox guest is nas?" })).toBeNull();
  expect(sent).toEqual(['POST /hosts/5/guest-link {"connectionId":1,"guest":100,"answer":"yes"}']);

  // An administrator can have IBRAMENU forget the link and look again.
  fireEvent.click(screen.getByRole("button", { name: "Forget the Proxmox guest of nas" }));
  expect(await screen.findByRole("group", { name: "Which Proxmox guest is nas?" })).toBeTruthy();
  expect(sent[1]).toBe("DELETE /hosts/5/guest-link");

  // An operator sees the question and no way to answer it.
  cleanup();
  role.current = "operator";
  window.history.replaceState(null, "", "/linux");
  render(<App />);
  const shown = await screen.findByRole("group", { name: "Which Proxmox guest is nas?" });
  expect(shown.textContent).toContain("Until an administrator answers");
  expect(screen.queryByRole("button", { name: /^Yes, nas is/ })).toBeNull();
});
