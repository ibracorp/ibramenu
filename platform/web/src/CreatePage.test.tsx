import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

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

const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };
const connection = { id: 1, address: "https://pve.example.net:8006", tokenId: "ibramenu@pve!ibramenu", version: "9.1.2" };
const withToken = { ...connection, createTokenId: "ibramenu-create@pve!create" };
const options = {
  nextId: 105,
  nodes: [
    {
      name: "pve1",
      cpus: 8,
      maxMemoryMb: 32768,
      bridges: ["vmbr0"],
      containerStorage: [{ name: "local-lvm", free: 50 * 2 ** 30 }],
      vmStorage: [{ name: "local-lvm", free: 50 * 2 ** 30 }],
      containerTemplates: [{ volume: "local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst", name: "debian-13-standard_13.1-2_amd64.tar.zst" }],
      vmTemplates: [
        { id: 9000, name: "debian-13-template", cloudInit: true, diskGb: 8, cores: 2, memoryMb: 2048 },
        { id: 9001, name: "old-template", cloudInit: false, diskGb: 8, cores: 2, memoryMb: 2048 },
      ],
    },
  ],
};
const run = {
  id: 7,
  connectionId: 1,
  address: "https://pve.example.net:8006",
  user: "Ada",
  kind: "vm",
  node: "pve1",
  guestId: 105,
  name: "docker-2",
  state: "failed",
  startedAt: 1798440000,
  steps: [
    { name: "clone", state: "ok" },
    { name: "configure", state: "ok" },
    { name: "resize", state: "failed", detail: "Proxmox said: storage is full" },
    { name: "start", state: "waiting" },
  ],
};

function open(...answers: [code: number, body: object][]) {
  window.history.pushState(null, "", "/create");
  const fetch = serverAnswers([200, signedIn], ...answers);
  render(<App />);
  return fetch;
}

test("explains the create token and saves it", async () => {
  const fetch = open(
    [200, { connections: [connection] }],
    [200, { runs: [] }],
    [200, { state: "confirm-rights", rights: ["Sys.Modify"] }],
    [200, { state: "saved", connection: withToken }],
    [200, { connections: [withToken] }],
    [200, { runs: [] }],
  );
  await screen.findByRole("heading", { name: "Create a server" });
  expect(await screen.findByText("Creating is off: IBRAMENU cannot make new guests on this server.")).toBeTruthy();
  press("Turn on creating for pve.example.net:8006");
  expect(screen.getByText(/A token that can create can therefore also delete/)).toBeTruthy();
  expect(screen.getByText(/pveum role add IbramenuCreate/).textContent).toContain("VM.Allocate VM.Clone");
  type("Create token ID", "ibramenu-create@pve!create");
  type("Create token secret", "secret-1");
  press("Turn on creating");
  expect(await screen.findByText("Sys.Modify")).toBeTruthy();
  press("Use it anyway");
  expect(await screen.findByText("Creating is on, with token ibramenu-create@pve!create.")).toBeTruthy();
  const [path, sent] = fetch.mock.calls[4] ?? [];
  expect(path).toBe("/api/v1/proxmox/1/create-token");
  expect(JSON.parse(String(sent?.body))).toEqual({ tokenId: "ibramenu-create@pve!create", secret: "secret-1", allowMore: true });
});

test("creates a virtual machine after a review", async () => {
  const fetch = open(
    [200, { connections: [withToken] }],
    [200, { runs: [] }],
    [200, options],
    [422, { error: "Proxmox already has a guest with this ID. Choose another ID." }],
    [202, run],
  );
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  await screen.findByLabelText("Kind");
  expect((screen.getByLabelText("ID") as HTMLInputElement).value).toBe("105");
  fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "vm" } });
  // The template without a Cloud-Init drive cannot be chosen.
  const template = screen.getByLabelText("Template to copy") as HTMLSelectElement;
  expect(template.value).toBe("9000");
  expect((within(template).getByText("old-template (9001), no Cloud-Init drive") as HTMLOptionElement).disabled).toBe(true);
  type("Name", "docker-2");
  type("Disk in GB", "40");
  type("Name to sign in with", "ada");
  type("Your public SSH key", "ssh-ed25519 AAAA ada@laptop");
  press("Review");
  expect(await screen.findByText("Create the virtual machine docker-2 with ID 105 on pve1?")).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(4); // nothing is sent before the person says yes
  press("Yes, create this virtual machine");
  expect((await screen.findByRole("alert")).textContent).toBe("Proxmox already has a guest with this ID. Choose another ID.");
  press("Yes, create this virtual machine");
  expect(await screen.findByText("docker-2 (virtual machine 105)")).toBeTruthy();
  const [path, sent] = fetch.mock.calls[5] ?? [];
  expect(path).toBe("/api/v1/create-runs");
  expect(JSON.parse(String(sent?.body))).toEqual({
    connectionId: 1,
    kind: "vm",
    node: "pve1",
    id: 105,
    name: "docker-2",
    template: "9000",
    storage: "local-lvm",
    diskGb: 40,
    cores: 2,
    memoryMb: 2048,
    bridge: "vmbr0",
    address: "dhcp",
    login: "ada",
    sshKey: "ssh-ed25519 AAAA ada@laptop",
    onBoot: true,
  });
});

test("shows where a run failed, and removes the new guest only after the name and the password", async () => {
  const removing = {
    ...run,
    state: "removed",
    steps: [...run.steps, { name: "stop", state: "skipped", detail: "It was not running." }, { name: "delete", state: "ok" }],
  };
  const fetch = open([200, { connections: [withToken] }], [200, { runs: [run] }], [200, { ...run, state: "failed" }], [202, removing]);
  const steps = within(await screen.findByRole("list", { name: "Steps for docker-2" })).getAllByRole("listitem");
  expect(steps.map((step) => step.textContent)).toEqual([
    "Copy the template into a new virtual machine: Done",
    "Set its size, network and sign-in: Done",
    "Grow its disk: FailedProxmox said: storage is full",
    "Start it: Not started",
  ]);
  expect(screen.getByText(/the new guest exists in Proxmox, and nothing was removed/)).toBeTruthy();

  press("Try again for docker-2");
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(4));
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/create-runs/7/retry");

  press("Remove docker-2");
  expect(screen.getByText(/That cannot be undone/)).toBeTruthy();
  type("Type docker-2 to confirm", "docker-2");
  type("Your password", "correct horse battery");
  press("Yes, delete it");
  expect(await screen.findByText("Removed again")).toBeTruthy();
  const [path, sent] = fetch.mock.calls[4] ?? [];
  expect(path).toBe("/api/v1/create-runs/7/remove");
  expect(JSON.parse(String(sent?.body))).toEqual({ confirm: "docker-2", password: "correct horse battery" });
});
