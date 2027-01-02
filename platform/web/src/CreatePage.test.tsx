import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { fieldProblem } from "./CreatePage";

afterEach(() => {
  cleanup();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
});

const app = (id: string, name: string, more: object = {}) => ({
  id,
  name,
  summary: `${name} does its thing.`,
  category: "media",
  maintainers: ["Sycotix"],
  architectures: ["amd64"],
  memoryMb: 1024,
  recipe: "a".repeat(64),
  images: [`example/${id}:1`],
  inputs: [],
  storage: [],
  access: [],
  hasWeb: true,
  ...more,
});
const catalogue = {
  apps: [
    app("jellyfin", "Jellyfin", { memoryMb: 2048, published: true, start: "setup" }),
    app("sonarr", "Sonarr", { published: true, start: "setup" }),
    app("portainer", "Portainer", { access: [{ type: "docker-socket", reason: "It manages Docker." }] }),
    app("unpackerr", "Unpackerr", { inputs: [{ name: "SONARR_API_KEY", type: "password", label: "Sonarr API key", required: true }] }),
  ],
  bundles: [{ id: "media", name: "Media server", summary: "Watch and download.", apps: ["jellyfin", "sonarr", "portainer"] }],
};

/** Lets the server give these answers, in this order. */
function serverAnswers(...answers: [code: number, body: object][]) {
  const fetch = vi.fn(async (path: string, _options?: RequestInit) => {
    // The apps to choose from are the same at any moment.
    if (path === "/api/v1/catalogue") return new Response(JSON.stringify(catalogue), { status: 200 });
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
        { id: 9000, name: "debian-13-template", cloudInit: true, diskGb: 8, cores: 2, memoryMb: 2048, firewall: true, vlan: 20 },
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
  expect(await screen.findByText("Creating is off: IBRAMENU can't create new guests on this server.")).toBeTruthy();
  press("Turn on creating for pve.example.net:8006");
  expect(screen.getByText(/a token that can create guests can also delete them/)).toBeTruthy();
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
  await screen.findByLabelText("Type");
  expect((screen.getByLabelText("ID") as HTMLInputElement).value).toBe("105");
  fireEvent.change(screen.getByLabelText("Type"), { target: { value: "vm" } });
  // The template without a Cloud-Init drive cannot be chosen.
  const template = screen.getByLabelText("Template to clone") as HTMLSelectElement;
  expect(template.value).toBe("9000");
  expect((within(template).getByText("old-template (9001), no Cloud-Init drive") as HTMLOptionElement).disabled).toBe(true);
  // What the template's network card carries is kept, and the form says so.
  expect(screen.getByText(/This template's network card has Proxmox's firewall turned on and is on VLAN 20\. The new machine keeps that/)).toBeTruthy();
  type("Name", "docker-2");
  type("Disk size (GB)", "40");
  type("Username", "ada");
  // The guest agent is on unless the person turns it off. Without a setup, the agent itself is theirs to install.
  expect((screen.getByLabelText("QEMU guest agent") as HTMLInputElement).checked).toBe(true);
  expect(screen.getByText(/IBRAMENU only turns the setting on\. Install the package qemu-guest-agent/)).toBeTruthy();
  // How to make a template is at hand, with this node's storage and network.
  expect(screen.queryByText(/qm template 9000/)).toBeNull();
  press("How do I create a template?");
  expect(screen.getByText(/qm template 9000/).textContent).toContain("qm set 9000 --scsi0 local-lvm:0,import-from=");
  expect(screen.getByText(/qm template 9000/).textContent).toContain("--net0 virtio,bridge=vmbr0 ");
  press("How do I create a template?");
  type("Console password (optional)", "correct-horse-battery");
  // The form says where the key comes from, for the name that was typed.
  press("Where do I get this key?");
  // One command for whichever kind of key the computer has: a Proxmox server often has only an RSA one.
  expect(screen.getByText(/cat ~\/\.ssh\/id_\*\.pub$/).textContent).toContain("|| ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519;");
  expect(document.body.textContent).not.toContain("cat ~/.ssh/id_ed25519.pub");
  expect(screen.getByText("ssh ada@its-address")).toBeTruthy();
  expect(screen.getByText(/you won't be able to log in at the Proxmox console/)).toBeTruthy();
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
    password: "correct-horse-battery",
    onBoot: true,
    guestAgent: true,
  });
});

test("a container can have a console password, and has no guest agent", async () => {
  const fetch = open([200, { connections: [withToken] }], [200, { runs: [] }], [200, options], [202, { ...run, kind: "container" }]);
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  await screen.findByLabelText("Type");
  expect(screen.queryByLabelText("QEMU guest agent")).toBeNull();
  expect(screen.queryByText(/This template's network card/)).toBeNull();
  type("Name", "pihole-2");
  type("Console password (optional)", "short");
  press("Review");
  expect(await screen.findByText(/A console password must be 12 to 64 characters/)).toBeTruthy();
  type("Console password (optional)", "correct-horse-battery");
  fireEvent.click(await screen.findByRole("button", { name: "Review" }));
  expect(await screen.findByText(/You sign in as root with the console password, on its console in Proxmox\./)).toBeTruthy();
  press("Yes, create this container");
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(5));
  const sent = JSON.parse(String(fetch.mock.calls[4]?.[1]?.body));
  expect(sent.password).toBe("correct-horse-battery");
  expect("guestAgent" in sent).toBe(false);
});

test("a run that is under way can be stopped, after a question", async () => {
  const going = { ...run, state: "running", steps: [{ name: "clone", state: "running" }, ...run.steps.slice(1).map((s) => ({ ...s, state: "waiting", detail: undefined }))] };
  const halted = { ...going, state: "failed", steps: [{ name: "clone", state: "stopped", detail: "Stopped by Ada." }, ...going.steps.slice(1)] };
  const fetch = open([200, { connections: [withToken] }], [200, { runs: [going] }], [200, halted]);
  press(await screen.findByRole("button", { name: "Stop creating docker-2" }).then((b) => b.getAttribute("aria-label")!));
  // Nothing is sent before the answer, and "Keep going" takes the question away.
  expect(screen.getByText("Stop creating docker-2?")).toBeTruthy();
  press("Keep going");
  expect(screen.queryByText("Stop creating docker-2?")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(3);
  press("Stop creating docker-2");
  press("Yes, stop");
  expect(await screen.findByText("Go on from the stopped step")).toBeTruthy();
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/create-runs/7/stop");
  // Stopped is not failed: the run says who stopped it, and nothing reads as an error.
  expect(screen.getAllByText("Stopped by you").length).toBe(2);
  expect(screen.queryByText("Stopped at a failed step")).toBeNull();
  expect(screen.getByText(/The run stopped before the guest was finished in Proxmox/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Stop creating docker-2" })).toBeNull();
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
    "Clone the template into a new virtual machine: Done",
    "Set its size, network and login: Done",
    "Resize its disk: FailedProxmox said: storage is full",
    "Start it: Not started",
  ]);
  expect(screen.getByText(/Nothing was removed: the new guest exists in Proxmox/)).toBeTruthy();

  press("Try again for docker-2");
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(4));
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/create-runs/7/retry");

  press("Remove docker-2");
  expect(screen.getByText(/This can't be undone/)).toBeTruthy();
  type("Type docker-2 to confirm", "docker-2");
  type("Your password", "correct horse battery");
  press("Yes, delete it");
  expect(await screen.findByText("Removed")).toBeTruthy();
  const [path, sent] = fetch.mock.calls[4] ?? [];
  expect(path).toBe("/api/v1/create-runs/7/remove");
  expect(JSON.parse(String(sent?.body))).toEqual({ confirm: "docker-2", password: "correct horse battery" });
});

test("sets up the new server when the agent port is open", async () => {
  const fetch = open(
    [200, { connections: [withToken] }],
    [200, { runs: [], setupPort: "8443" }],
    [200, options],
    [202, { ...run, state: "running" }],
  );
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  await screen.findByLabelText("Type");
  expect((screen.getByLabelText("Set it up") as HTMLSelectElement).value).toBe("manage");
  type("Name", "media-1");
  fireEvent.click(screen.getByLabelText("Install Docker, ready for apps"));
  expect(screen.getByText(/Docker in a container is advanced/)).toBeTruthy();
  // A bundle ticks its apps. One that needs extra access can't go on a new server.
  fireEvent.click(await screen.findByRole("button", { name: /Media server/ }));
  expect(screen.getByText(/2 apps chosen\. Together they recommend about 3\.0 GiB of memory, and this server gets 2048 MB\./).textContent).toContain(
    "Give it more memory above",
  );
  expect((screen.getByLabelText(/Portainer/) as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByLabelText(/Unpackerr/) as HTMLInputElement).disabled).toBe(true);
  fireEvent.click(screen.getByLabelText(/Sonarr/));
  fireEvent.click(screen.getByLabelText(/Sonarr/));
  type("Address of this IBRAMENU", "ibramenu.lan/path");
  press("Review");
  expect((await screen.findByRole("alert")).textContent).toContain("Enter the address of this IBRAMENU");
  type("Address of this IBRAMENU", "ibramenu.lan");
  press("Review");
  expect(await screen.findByText("Create the container media-1 with ID 105 on pve1?")).toBeTruthy();
  expect(screen.getByText(/The agent connects to https:\/\/ibramenu.lan:8443\./)).toBeTruthy();
  expect(screen.getByText("Docker in a container needs one setting that only root on the node can change.")).toBeTruthy();
  expect(screen.getByText(/installs these 2 apps with default settings, one after the other: Jellyfin, Sonarr\./)).toBeTruthy();
  // The new server's address comes from the network, so nobody knows yet who can reach its apps.
  const reach = screen.getByRole("note", { name: "Who can reach this" });
  expect(reach.textContent).toContain("media-1 gets its address from your network, so IBRAMENU can't tell yet whether it can be reached from the internet.");
  expect(reach.textContent).toContain("First visitor becomes the administrator: Jellyfin, Sonarr");
  // With a public address typed, the review warns in red.
  press("Back");
  fireEvent.change(screen.getByLabelText("Address"), { target: { value: "fixed" } });
  type("IP address (CIDR)", "203.0.114.7/24");
  type("Gateway", "203.0.114.1");
  press("Review");
  const warning = await screen.findByRole("note", { name: "Who can reach this" });
  expect(warning.className).toBe("reach bad");
  expect(warning.textContent).toContain("203.0.114.7 is an address on the internet, so anyone can reach these apps as soon as they start");
  press("Back");
  fireEvent.change(screen.getByLabelText("Address"), { target: { value: "dhcp" } });
  press("Review");
  await screen.findByText("Create the container media-1 with ID 105 on pve1?");
  press("Yes, create this container");
  await screen.findByText("docker-2 (virtual machine 105)");
  const sent = fetch.mock.calls.find(([path, options]) => path === "/api/v1/create-runs" && options?.method === "POST");
  expect(JSON.parse(String(sent?.[1]?.body)).setup).toEqual({
    level: "manage",
    docker: true,
    server: "https://ibramenu.lan:8443",
    apps: ["jellyfin", "sonarr"],
  });
});

test("a virtual machine with an address from the network is asked for it later", async () => {
  const paused = {
    ...run,
    state: "paused",
    asksAddress: true,
    setup: { level: "manage", docker: false, server: "https://localhost:8443" },
    steps: [
      { name: "clone", state: "ok" },
      { name: "start", state: "ok" },
      { name: "address", state: "asking", detail: "The machine gets its address from your network." },
      { name: "agent", state: "waiting" },
    ],
  };
  const fetch = open(
    [200, { connections: [withToken] }],
    [200, { runs: [], setupPort: "8443" }],
    [200, options],
    [202, paused],
    [202, { ...paused, state: "running", hostAddress: "192.0.2.88", steps: paused.steps.map((s) => ({ ...s, state: "ok" })) }],
  );
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  fireEvent.change(await screen.findByLabelText("Type"), { target: { value: "vm" } });
  type("Name", "docker-2");
  type("Username", "ada");
  type("Your public SSH key", "ssh-ed25519 AAAA ada@laptop");
  press("Review");
  expect(await screen.findByText("You may be asked for the machine's address.")).toBeTruthy();
  press("Yes, create this virtual machine");
  type(await screen.findByLabelText("Address of docker-2").then((f) => f.getAttribute("aria-label") ?? "Address of docker-2"), "192.0.2.88");
  press("Continue");
  await screen.findByText("In progress");
  expect(fetch.mock.calls[5]?.[0]).toBe("/api/v1/create-runs/7/address");
  expect(JSON.parse(String(fetch.mock.calls[5]?.[1]?.body))).toEqual({ address: "192.0.2.88" });
});

test("only creating needs no address of IBRAMENU", async () => {
  open([200, { connections: [withToken] }], [200, { runs: [], setupPort: "8443" }], [200, options]);
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  await screen.findByLabelText("Type");
  type("Name", "media-1");
  fireEvent.change(screen.getByLabelText("Set it up"), { target: { value: "none" } });
  expect(screen.queryByLabelText("Address of this IBRAMENU")).toBeNull();
  press("Review");
  expect(await screen.findByText("IBRAMENU just creates it. Nothing is installed on it.")).toBeTruthy();
});

test("a paused run shows the command and goes on when asked", async () => {
  const setup = { level: "manage", docker: true, server: "https://ibramenu.lan:8443" };
  const paused = {
    ...run,
    kind: "container",
    name: "media-1",
    state: "paused",
    setup,
    steps: [
      { name: "create", state: "ok" },
      { name: "keyctl", state: "asking", detail: "pct set 105 --features nesting=1,keyctl=1" },
      { name: "start", state: "waiting" },
      { name: "agent", state: "waiting" },
      { name: "backup", state: "waiting" },
    ],
  };
  const done = {
    ...paused,
    state: "ok",
    hostAddress: "192.0.2.77",
    steps: [
      { name: "create", state: "ok" },
      { name: "keyctl", state: "ok" },
      { name: "start", state: "ok" },
      { name: "agent", state: "ok" },
      { name: "backup", state: "attention", detail: "No backup job covers it yet." },
    ],
  };
  const fetch = open([200, { connections: [withToken] }], [200, { runs: [paused] }], [202, done]);
  expect(await screen.findByText("pct set 105 --features nesting=1,keyctl=1")).toBeTruthy();
  expect(screen.getByText("This step needs you.")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Keep media-1 as is" })).toBeTruthy();
  press("Continue with media-1");
  expect(await screen.findByText(/The new server is ready at 192.0.2.77\./)).toBeTruthy();
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/create-runs/7/retry");
  expect(screen.getByText("Needs attention").className).toBe("bad");
  expect(screen.getByRole("link", { name: "install one on the Apps page" }).getAttribute("href")).toBe("/apps");
  expect(screen.getByText("No backup job covers it yet.")).toBeTruthy();
  expect(screen.getAllByRole("link", { name: "Linux servers" }).some((a) => a.closest("li.cards li, ul.cards li") && a.getAttribute("href") === "/linux")).toBe(true);
});

test("keeps a guest as it is after a failed step", async () => {
  const kept = { ...run, state: "kept", steps: run.steps.map((s) => (s.state === "ok" ? s : { ...s, state: "skipped" })) };
  const fetch = open([200, { connections: [withToken] }], [200, { runs: [run] }], [200, kept]);
  press(await screen.findByRole("button", { name: "Keep docker-2 as is" }).then((b) => b.getAttribute("aria-label")!));
  expect(await screen.findByText("Kept as is")).toBeTruthy();
  expect(fetch.mock.calls[3]?.[0]).toBe("/api/v1/create-runs/7/keep");
  expect(screen.queryByRole("button", { name: "Remove docker-2" })).toBeNull();
});

test("a node without a template shows how to make one", async () => {
  const bare = { ...options, nodes: [{ ...options.nodes[0], vmTemplates: [options.nodes[0]!.vmTemplates[1]] }] };
  open([200, { connections: [withToken] }], [200, { runs: [] }], [200, bare]);
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  fireEvent.change(await screen.findByLabelText("Type"), { target: { value: "vm" } });
  expect(screen.getByText(/This node has no template to clone yet/)).toBeTruthy();
  expect(screen.getByText(/qm template 9000/)).toBeTruthy();
});

test("a finished machine with a console password gets a reminder", async () => {
  const done = { ...run, state: "ok", consolePassword: true, steps: run.steps.map((s) => ({ ...s, state: "ok", detail: undefined })) };
  open([200, { connections: [withToken] }], [200, { runs: [done] }]);
  expect(await screen.findByText("About the console password.")).toBeTruthy();
  expect(screen.getByText("PasswordAuthentication no")).toBeTruthy();
  expect(document.body.textContent).not.toContain("correct-horse");
});

test("a run says which apps were installed and which weren't", async () => {
  const done = {
    ...run,
    state: "ok",
    hostId: 4,
    setup: { level: "manage", docker: true, server: "https://localhost:8443", apps: ["jellyfin", "sonarr"] },
    appSet: {
      id: 2,
      hostId: 4,
      hostName: "docker-2",
      user: "Ada",
      state: "partly",
      detail: "Installed 1 of 2 apps. Not installed: Sonarr. Each one below says why.",
      startedAt: 1798440100,
      finishedAt: 1798440200,
      items: [
        { app: "jellyfin", name: "Jellyfin", state: "ok" },
        { app: "sonarr", name: "Sonarr", state: "failed", detail: "Web interface port: port 8989 is already in use on this host. Choose another." },
      ],
    },
    steps: [
      { name: "clone", state: "ok" },
      { name: "docker", state: "ok" },
      { name: "apps", state: "attention", detail: "Installed 1 of 2 apps. Not installed: Sonarr. Each one below says why." },
      { name: "backup", state: "ok" },
    ],
  };
  open([200, { connections: [withToken] }], [200, { runs: [done], setupPort: "8443" }]);
  const steps = within(await screen.findByRole("list", { name: "Steps for docker-2" }));
  expect(steps.getByText("Install the apps")).toBeTruthy();
  expect(steps.getByText("Installed").className).toBe("good");
  expect(steps.getByText("Not installed").className).toBe("bad");
  expect(steps.getByText(/port 8989 is already in use/)).toBeTruthy();
  expect(screen.getByText(/Open each new app now and set up its first account/)).toBeTruthy();
});

test("each field says what is wrong with it, before the review", async () => {
  const fetch = open([200, { connections: [withToken] }], [200, { runs: [] }], [200, options]);
  press(await screen.findByRole("button", { name: "Create a server on pve.example.net:8006" }).then((b) => b.getAttribute("aria-label")!));
  await screen.findByLabelText("Type");
  type("Name", "Media Box");
  // Nothing is said while the person is still typing in a field.
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.blur(screen.getByLabelText("Name"));
  expect(screen.getByRole("alert").textContent).toContain("lowercase letters, digits and dashes");
  expect(screen.getByLabelText("Name").getAttribute("aria-invalid")).toBe("true");
  type("Name", "media-1");
  expect(screen.queryByRole("alert")).toBeNull();

  fireEvent.change(screen.getByLabelText("Address"), { target: { value: "fixed" } });
  type("IP address (CIDR)", "192.0.2.50");
  fireEvent.blur(screen.getByLabelText("IP address (CIDR)"));
  expect(screen.getByRole("alert").textContent).toBe(
    "Add the size of the network after the address. On most home networks that is /24, so 192.0.2.50/24.",
  );
  // "Review" stays on the form, puts the person in the first such field and marks the others too.
  type("Gateway", "192.0.3.1");
  type("CPU cores", "64");
  press("Review");
  expect(await screen.findByText("Some fields above need a change first. Each one says what to change.")).toBeTruthy();
  expect(screen.getByText(/^CPU cores must be between 1 and \d+, the number this node has\.$/)).toBeTruthy();
  expect(document.activeElement).toBe(screen.getByLabelText("CPU cores"));
  expect(screen.queryByText(/^Create the container/)).toBeNull();
  type("CPU cores", "2");
  type("IP address (CIDR)", "192.0.2.50/24");
  expect(screen.getByText("The gateway must be on the same network as the address above.")).toBeTruthy();
  type("Gateway", "192.0.2.50");
  expect(screen.getByText(/^The gateway can't be the server's own address\./)).toBeTruthy();
  type("Gateway", "192.0.2.1");
  press("Review");
  expect(await screen.findByText("Create the container media-1 with ID 105 on pve1?")).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(4);
});

test("setting up is refused for a template that isn't Debian or Ubuntu", () => {
  const typed = { kind: "container", setup: "manage", template: "local:vztmpl/alpine-3.23-default_20260116_amd64.tar.xz" } as Parameters<typeof fieldProblem>[1];
  expect(fieldProblem("setup", typed, { setupPort: "8443" })).toContain("only set up a server that runs Debian or Ubuntu");
  expect(fieldProblem("setup", { ...typed, setup: "none" }, { setupPort: "8443" })).toBeUndefined();
  expect(fieldProblem("setup", { ...typed, template: "local:vztmpl/ubuntu-24.04-standard_24.04-2_amd64.tar.zst" }, { setupPort: "8443" })).toBeUndefined();
  expect(fieldProblem("setup", { ...typed, kind: "vm", template: "9000" }, { setupPort: "8443" })).toBeUndefined();
});
