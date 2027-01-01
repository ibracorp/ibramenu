import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
});

type Answer = [code: number, body: object];

/** Lets the server answer each address with what is listed for it, and keeps what was asked. */
function serverAt(answers: Record<string, Answer | (() => Answer)>) {
  const asked: { route: string; body?: unknown }[] = [];
  const fetch = vi.fn(async (path: string, options?: RequestInit) => {
    const route = `${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`;
    asked.push({ route, body: options?.body ? JSON.parse(String(options.body)) : undefined });
    const next = answers[route];
    if (!next) throw new TypeError(`no answer for ${route}`);
    const [code, body] = typeof next === "function" ? next() : next;
    return new Response(JSON.stringify(body), { status: code });
  });
  vi.stubGlobal("fetch", fetch);
  return asked;
}

const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const button = (name: string) => screen.queryByRole("button", { name });
const as = (role: string) => ({ state: "signed-in", name: "Ada", version: "1.2.3", role });

const gib = 2 ** 30;
const proxmox = (role: string): Record<string, Answer> => ({
  "GET /session": [200, as(role)],
  "GET /proxmox": [
    200,
    { connections: [{ id: 3, address: "https://pve.example.net:8006", tokenId: "a@pve!b", actionTokenId: "ops@pve!actions", version: "8.4.1" }] },
  ],
  "GET /proxmox/3/inventory": [
    200,
    {
      nodes: [{ name: "pve1", online: true, cpu: 0.07, cpus: 8, memory: 12 * gib, maxMemory: 32 * gib, uptime: 86400 }],
      guests: [
        { id: 100, name: "docker", kind: "vm", node: "pve1", status: "running", template: false, cpu: 0.1, cpus: 4, memory: gib, maxMemory: 8 * gib, uptime: 3600, noBackup: false },
        { id: 101, name: "spare", kind: "vm", node: "pve1", status: "stopped", template: false, cpu: 0, cpus: 2, memory: 0, maxMemory: 4 * gib, uptime: 0, noBackup: true },
      ],
      storage: [],
      backupJobs: [],
    },
  ],
  "GET /proxmox/3/jobs": [200, { jobs: [] }],
  "GET /proxmox/3/guests/100/snapshots": [200, { snapshots: [{ name: "clean-install", time: 1_798_000_000, description: "" }] }],
});

async function openProxmox(role: string) {
  window.history.replaceState(null, "", "/proxmox");
  serverAt(proxmox(role));
  render(<App />);
  await screen.findByRole("rowheader", { name: "docker" });
}

test("a viewer sees the Proxmox server and is offered nothing that changes it", async () => {
  await openProxmox("viewer");
  expect(screen.getByText("Viewer")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "Create" })).toBeNull();
  for (const name of ["Remove pve.example.net:8006", "Turn off actions for pve.example.net:8006", "Change permissions for pve.example.net:8006", "Start spare", "Stop docker", "Shut down docker"]) {
    expect(button(name), name).toBeNull();
  }
  expect(screen.queryByRole("heading", { name: "Connect a Proxmox server" })).toBeNull();

  // The snapshots can be read, and that is all.
  press("Snapshots of docker");
  await screen.findByRole("rowheader", { name: "clean-install" });
  expect(button("Roll back to clean-install")).toBeNull();
  expect(button("Take snapshot")).toBeNull();
});

test("an operator runs guests and takes snapshots, but can't roll back, delete or connect", async () => {
  await openProxmox("operator");
  expect(screen.getByText("Operator")).toBeTruthy();
  expect(button("Start spare")).toBeTruthy();
  expect(button("Stop docker")).toBeTruthy();
  expect(button("Remove pve.example.net:8006")).toBeNull();
  expect(button("Change permissions for pve.example.net:8006")).toBeNull();
  expect(screen.queryByRole("heading", { name: "Connect a Proxmox server" })).toBeNull();

  press("Snapshots of docker");
  await screen.findByRole("rowheader", { name: "clean-install" });
  expect(button("Take snapshot")).toBeTruthy();
  expect(button("Roll back to clean-install")).toBeNull();
  expect(button("Delete clean-install")).toBeNull();
  expect(screen.getByText("Rolling back to a snapshot or deleting one is for administrators.")).toBeTruthy();
});

test("an administrator is offered everything, and no role is shown beside the name", async () => {
  await openProxmox("admin");
  expect(screen.queryByText("Administrator")).toBeNull();
  expect(screen.getByRole("link", { name: "Create" })).toBeTruthy();
  expect(button("Remove pve.example.net:8006")).toBeTruthy();
  expect(button("Change permissions for pve.example.net:8006")).toBeTruthy();
  press("Snapshots of docker");
  await screen.findByRole("rowheader", { name: "clean-install" });
  expect(button("Roll back to clean-install")).toBeTruthy();
});

const linux = (role: string): Record<string, Answer> => ({
  "GET /session": [200, as(role)],
  "GET /hosts": [
    200,
    {
      hosts: [
        {
          id: 4, name: "media", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0",
          agentUpdate: { version: "3.0.1", way: "button" },
          limits: { system: "manage", services: "manage", docker: "manage" },
        },
      ],
      agentPort: { port: "8443", pin: "sha256:abc", architectures: ["amd64"], releases: { amd64: "3.0.1" } },
    },
  ],
  "GET /hosts/4/jobs": [200, { jobs: [] }],
  "GET /hosts/4/services": [
    200,
    { services: [{ unit: "smbd.service", description: "Samba", load: "loaded", active: "failed", sub: "failed", enabled: "enabled" }] },
  ],
});

async function openLinux(role: string) {
  window.history.replaceState(null, "", "/linux");
  serverAt(linux(role));
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
}

test("a viewer reads a Linux server's services without a way to restart one", async () => {
  await openLinux("viewer");
  expect(button("Remove media")).toBeNull();
  expect(button("Plan a patch run")).toBeNull();
  expect(screen.queryByRole("heading", { name: "Add a Linux server" })).toBeNull();
  press("Services on media");
  await screen.findByText("smbd");
  expect(button("Restart smbd")).toBeNull();
});

test("an operator restarts services and plans patch runs, but can't add or remove servers", async () => {
  await openLinux("operator");
  expect(button("Remove media")).toBeNull();
  expect(screen.queryByRole("heading", { name: "Add a Linux server" })).toBeNull();
  expect(button("Plan a patch run")).toBeTruthy();
  press("Services on media");
  await screen.findByText("smbd");
  expect(button("Restart smbd")).toBeTruthy();
});

test("pages for administrators say so, and ask the server for nothing", async () => {
  window.history.replaceState(null, "", "/backup");
  const asked = serverAt({ "GET /session": [200, as("operator")] });
  render(<App />);
  expect(await screen.findByText("Backing up and restoring IBRAMENU is for administrators.")).toBeTruthy();
  cleanup();
  window.history.replaceState(null, "", "/create");
  render(<App />);
  expect(await screen.findByText("Creating containers and virtual machines is for administrators.")).toBeTruthy();
  expect(asked.map((request) => request.route)).toEqual(["GET /session", "GET /session"]);
});

test("the Account page tells a viewer their role and shows no list of people", async () => {
  window.history.replaceState(null, "", "/account");
  const asked = serverAt({ "GET /session": [200, as("viewer")], "GET /account": [200, { twoFactor: false, recoveryCodesLeft: 0 }] });
  render(<App />);
  expect(await screen.findByText(/Sees everything, changes nothing\./)).toBeTruthy();
  expect(screen.getByText(/ask an administrator to change your role/)).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "People" })).toBeNull();
  expect(screen.queryByRole("link", { name: "Back up or restore IBRAMENU" })).toBeNull();
  expect(asked.some((request) => request.route === "GET /people")).toBe(false);
});

test("an administrator adds a person, changes their role and removes them", async () => {
  window.history.replaceState(null, "", "/account");
  const people = [{ id: 1, name: "Ada", role: "admin", twoFactor: true, createdAt: 1_798_000_000 }];
  const bob = { id: 2, name: "Bob", role: "viewer", twoFactor: false, createdAt: 1_798_100_000 };
  const asked = serverAt({
    "GET /session": [200, as("admin")],
    "GET /account": [200, { twoFactor: true, recoveryCodesLeft: 10 }],
    "GET /people": () => [200, { people: [...people] }],
    "POST /people": () => {
      people.push(bob);
      return [200, bob];
    },
    "PUT /people/2/role": () => {
      people[1] = { ...bob, role: "operator" };
      return [200, people[1]];
    },
    "POST /people/2/remove": () => {
      people.pop();
      return [200, {}];
    },
  });
  render(<App />);
  await screen.findByRole("rowheader", { name: /^Ada/ });
  // Nobody changes their own role or removes themselves.
  expect(button("Change the role of Ada")).toBeNull();
  expect(button("Remove Ada")).toBeNull();

  press("Add a person");
  type("Name", " Bob ");
  type("Password for them", "a password for bob");
  type("Confirm their password", "a password for bobb");
  type("Confirm with your password", "correct horse battery");
  // Ada uses two-factor codes, so each change asks for one.
  type("Your two-factor code", "123456");
  press("Add person");
  expect((await screen.findByRole("alert")).textContent).toBe("The two passwords don't match.");
  type("Confirm their password", "a password for bob");
  press("Add person");
  expect(await screen.findByText("Bob can sign in now.")).toBeTruthy();
  expect(asked.find((request) => request.route === "POST /people")?.body).toEqual({
    name: "Bob",
    role: "viewer",
    newPassword: "a password for bob",
    password: "correct horse battery",
    code: "123456",
  });
  await screen.findByRole("rowheader", { name: "Bob" });

  press("Change the role of Bob");
  fireEvent.click(screen.getByRole("radio", { name: /^Operator/ }));
  type("Confirm with your password", "correct horse battery");
  type("Your two-factor code", "234567");
  press("Save role");
  expect(await screen.findByText("Bob is now an operator.")).toBeTruthy();
  expect(asked.find((request) => request.route === "PUT /people/2/role")?.body).toEqual({
    role: "operator",
    password: "correct horse battery",
    code: "234567",
  });

  press("Remove Bob");
  type("Confirm with your password", "correct horse battery");
  type("Your two-factor code", "345678");
  press("Yes, remove Bob");
  expect(await screen.findByText("Bob has been removed.")).toBeTruthy();
  expect(asked.find((request) => request.route === "POST /people/2/remove")?.body).toEqual({
    password: "correct horse battery",
    code: "345678",
  });
  expect(screen.queryByRole("rowheader", { name: "Bob" })).toBeNull();
});
