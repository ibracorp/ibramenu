import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { appState } from "./AppsPage";
import type { HostApp } from "./api";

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

const sent = (fetch: ReturnType<typeof serverAt>, path: string) =>
  fetch.mock.calls.filter(([to, options]) => to === `/api/v1${path}` && options?.method === "POST").map(([, options]) => JSON.parse(String(options?.body)));

const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const host = (docker: string) => ({
  id: 4, name: "media", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits: { system: "off", services: "off", docker },
});
const sonarr = {
  id: "sonarr", name: "Sonarr", summary: "Finds, downloads and organises TV series.", category: "media", maintainers: ["Sycotix"], architectures: ["amd64"],
  recipe: "a".repeat(64), images: ["linuxserver/sonarr:4.0.20"], hasWeb: true, version2: true, version2Notes: "The skin of version 2 is not carried over.",
  inputs: [
    { name: "WEB_PORT", type: "port", label: "Web interface port", default: "8989" },
    { name: "MEDIA_PATH", type: "path", label: "Media folder", default: "/mnt/media" },
  ],
  storage: [{ label: "Settings and database", where: "./config", backup: true }], access: [],
};
const dozzle = {
  id: "dozzle", name: "Dozzle", summary: "Shows the logs of your containers.", category: "monitoring", maintainers: ["Sycotix"], architectures: ["amd64"],
  recipe: "b".repeat(64), images: ["amir20/dozzle:v11"], hasWeb: true, inputs: [], storage: [],
  access: [{ type: "docker-socket", reason: "Dozzle reads the logs of the other containers through Docker." }],
};
const job = { id: 9, hostId: 4, hostName: "media", user: "Ada", state: "queued", startedAt: 1_800_000_000 };
const plan = (values: object[], more: object = {}) => ({
  app: "sonarr", mode: "install", ok: true, folder: "/opt/appdata/sonarr", checks: [{ state: "ok", text: "Docker Compose 2.40 is installed." }],
  values, steps: ["Write the app's files to /opt/appdata/sonarr", "Start the app"], ...more,
});
const usual = [
  { name: "HOST_ADDRESS", value: "192.0.2.10", from: "default" },
  { name: "WEB_PORT", value: "8989", from: "default" },
  { name: "MEDIA_PATH", value: "/mnt/media", from: "default" },
];

const base = (docker: string, apps: object[] = []): Record<string, [number, object]> => ({
  "GET /session": [200, { state: "signed-in", name: "Ada", version: "1.2.3" }],
  "GET /hosts": [200, { hosts: [host(docker)] }],
  "GET /catalogue": [200, { apps: [dozzle, sonarr] }],
  "GET /hosts/4/apps": [200, { apps, outdated: [], access: [], folders: ["/mnt"] }],
  "GET /hosts/4/jobs": [200, { jobs: [] }],
  "GET /hosts/4/apps/progress": [200, { running: false, steps: [] }],
});

async function openApps() {
  window.history.replaceState(null, "", "/apps");
  render(<App />);
  await screen.findByRole("heading", { name: "On media" });
}

test("says what state an app is in", () => {
  const state = (app: Partial<HostApp>) => appState({ id: "a", name: "A", folder: "/x", state: "installed", containers: 2, running: 2, ...app });
  expect(state({})).toEqual({ words: "Installed and running", tone: "good" });
  expect(state({ running: 1 }).tone).toBe("bad");
  expect(state({ state: "removed" }).words).toBe("Removed, its data is kept");
  expect(state({ state: "version-2", running: 0 }).words).toBe("Installed by IBRAMENU 2, stopped");
});

test("finds an app, shows what it needs, checks it on the server and installs it", async () => {
  const fetch = serverAt({
    ...base("manage"),
    "POST /hosts/4/apps/sonarr/plan": [200, plan(usual)],
    "POST /hosts/4/apps/sonarr/apply": [202, { ...job, action: "app-install", subject: "Sonarr" }],
  });
  await openApps();
  expect(screen.getByText("No app from the catalogue is on this server yet.")).toBeTruthy();
  fireEvent.change(screen.getByLabelText("Find an app"), { target: { value: "tv" } });
  expect(screen.queryByText("Dozzle")).toBeNull();

  press("Install Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Install Sonarr" }));
  expect(panel.getByText(/Nothing special. It runs as a normal container/)).toBeTruthy();
  // The form starts with what the server would use, and only a change is sent.
  expect(((await panel.findByLabelText("Address people reach this server at")) as HTMLInputElement).value).toBe("192.0.2.10");
  expect(panel.queryByRole("button", { name: "Install Sonarr on media" })).toBeNull(); // not before it is checked
  fireEvent.change(panel.getByLabelText("Web interface port"), { target: { value: "8990" } });
  press("Check on media");
  await panel.findByText("Docker Compose 2.40 is installed.");
  expect(sent(fetch, "/hosts/4/apps/sonarr/plan").at(-1)).toEqual({ mode: "install", values: { WEB_PORT: "8990" } });
  expect(panel.getByText("Start the app")).toBeTruthy();

  press("Install Sonarr on media");
  await screen.findByText("Waiting for the server");
  // The install names the recipe that was shown.
  expect(sent(fetch, "/hosts/4/apps/sonarr/apply")).toEqual([{ mode: "install", recipe: "a".repeat(64), values: { WEB_PORT: "8990" } }]);
});

test("a change of a setting needs a new check, and a check that stops offers no install", async () => {
  const stopped = plan(usual, { ok: false, checks: [{ state: "stop", text: "Web interface port: port 8989 is already in use on this host. Choose another." }] });
  serverAt({ ...base("manage"), "POST /hosts/4/apps/sonarr/plan": [200, stopped] });
  await openApps();
  press("Install Sonarr");
  await screen.findByRole("group", { name: "Install Sonarr" });
  await screen.findByDisplayValue("192.0.2.10");
  press("Check on media");
  await screen.findByText(/port 8989 is already in use/);
  expect(screen.getByText("Nothing was changed. Put right what is in the way, then check again.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Install Sonarr on media" })).toBeNull();
  fireEvent.change(screen.getByLabelText("Web interface port"), { target: { value: "8991" } });
  expect(screen.queryByText(/port 8989 is already in use/)).toBeNull();
});

test("shows special access with its reason, and how the server would allow it", async () => {
  serverAt({ ...base("manage"), "POST /hosts/4/apps/dozzle/plan": [422, { error: "refused" }] });
  await openApps();
  press("Install Dozzle");
  const panel = within(await screen.findByRole("group", { name: "Install Dozzle" }));
  expect(panel.getByText(/Controls Docker on the server, which equals full control of the server/)).toBeTruthy();
  expect(panel.getByText(/Dozzle reads the logs of the other containers/)).toBeTruthy();
  expect(panel.getByRole("note").textContent).toContain('"docker-socket"');
});

test("a server that only lets IBRAMENU look offers no changes", async () => {
  serverAt(base("read-only", [{ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1, address: "http://192.0.2.10:8989/" }]));
  await openApps();
  await screen.findByText("Installed and running");
  expect(screen.getByRole("link", { name: "Open" }).getAttribute("href")).toBe("http://192.0.2.10:8989/");
  expect(screen.queryByRole("button", { name: "Install Dozzle" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Remove Sonarr" })).toBeNull();
  expect(screen.getByText(/This server only lets IBRAMENU look at Docker/)).toBeTruthy();
});

test("removing keeps the data unless it is chosen, and deleting asks for the password", async () => {
  const fetch = serverAt({
    ...base("manage", [{ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1 }]),
    "POST /hosts/4/apps/sonarr/remove": [202, { ...job, action: "app-remove-data", subject: "Sonarr" }],
  });
  await openApps();
  press("Remove Sonarr");
  const ask = within(await screen.findByRole("form", { name: "Remove Sonarr" }));
  expect(ask.getByRole("button", { name: "Remove Sonarr, keep its data" })).toBeTruthy();
  expect(ask.queryByLabelText("Your password, to confirm")).toBeNull();
  fireEvent.click(ask.getByLabelText("Also delete its data"));
  expect(ask.getByText(/for good/)).toBeTruthy();
  fireEvent.change(ask.getByLabelText("Your password, to confirm"), { target: { value: "secret words" } });
  fireEvent.click(ask.getByRole("button", { name: "Remove Sonarr and delete its data" }));
  await screen.findByText("Waiting for the server");
  expect(sent(fetch, "/hosts/4/apps/sonarr/remove")).toEqual([{ deleteData: true, password: "secret words" }]);
});

test("takes over an app of IBRAMENU 2 with the values it found", async () => {
  const found = [
    { name: "WEB_PORT", value: "7070", from: "version-2" },
    { name: "MEDIA_PATH", value: "/mnt/media", from: "default" },
    { name: "API_KEY", secret: true, from: "version-2" },
  ];
  const fetch = serverAt({
    ...base("manage", [{ id: "sonarr", name: "Sonarr", state: "version-2", folder: "/opt/appdata/sonarr", containers: 1, running: 1 }]),
    "POST /hosts/4/apps/sonarr/plan": [200, plan(found, { mode: "adopt", images: ["linuxserver/sonarr:3 -> linuxserver/sonarr:4.0.20"], mounts: ["/mnt/tv:/media"] })],
    "POST /hosts/4/apps/sonarr/apply": [202, { ...job, action: "app-adopt", subject: "Sonarr" }],
  });
  await openApps();
  await screen.findByText("Installed by IBRAMENU 2, running");
  expect(screen.queryByRole("button", { name: "Remove Sonarr" })).toBeNull();
  press("Take over Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Take over Sonarr" }));
  expect(panel.getByText(/leaves its data where it is/)).toBeTruthy();
  expect(((await panel.findByDisplayValue("7070")) as HTMLInputElement).id).toBe("app-WEB_PORT");
  fireEvent.change(panel.getByLabelText("Media folder"), { target: { value: "/mnt/tv" } });
  press("Check on media");
  await panel.findByText(/linuxserver\/sonarr:3 -> linuxserver\/sonarr:4.0.20/);
  expect(panel.getByText("/mnt/tv:/media")).toBeTruthy();
  expect(panel.getByRole("row", { name: /API_KEY Not shown from IBRAMENU 2/ })).toBeTruthy();
  fireEvent.click(panel.getByRole("button", { name: "Take over Sonarr on media" }));
  await screen.findByText("Waiting for the server");
  // The port that IBRAMENU 2 used is not sent as a choice: the server keeps it itself.
  expect(sent(fetch, "/hosts/4/apps/sonarr/apply")).toEqual([{ mode: "adopt", recipe: "a".repeat(64), values: { MEDIA_PATH: "/mnt/tv" } }]);
});

test("says plainly that a recipe was never started, and what it needs from outside", async () => {
  const traefik = {
    ...dozzle, id: "traefik", name: "Traefik", summary: "Gives your apps their own web addresses.", category: "networking", recipe: "c".repeat(64), access: [],
    untested: true, accounts: ["A domain name managed by Cloudflare"], conflicts: ["Nginx Proxy Manager", "SWAG"],
  };
  serverAt({ ...base("manage"), "GET /catalogue": [200, { apps: [dozzle, sonarr, traefik] }], "POST /hosts/4/apps/traefik/plan": [422, { error: "refused" }] });
  await openApps();
  expect(screen.getByText(/not tested yet/)).toBeTruthy();
  press("Install Traefik");
  const panel = within(await screen.findByRole("group", { name: "Install Traefik" }));
  expect(panel.getByRole("note").textContent).toContain("nobody has started it yet");
  expect(panel.getByText("A domain name managed by Cloudflare")).toBeTruthy();
  expect(panel.getByText(/cannot be on a server together with Nginx Proxy Manager or SWAG/)).toBeTruthy();
});
