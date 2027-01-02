import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { appState } from "./AppsPage";
import { reachOf } from "./Reach";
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
  "GET /hosts/4/app-sets": [200, { set: null }],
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
  expect(state({ state: "removed" }).words).toBe("Removed, data kept");
  expect(state({ state: "version-2", running: 0 }).words).toBe("Installed by IBRAMENU 2, stopped");
});

test("finds an app, shows what it needs, checks it on the server and installs it", async () => {
  const fetch = serverAt({
    ...base("manage"),
    "POST /hosts/4/apps/sonarr/plan": [200, plan(usual)],
    "POST /hosts/4/apps/sonarr/apply": [202, { ...job, action: "app-install", subject: "Sonarr" }],
  });
  await openApps();
  expect(screen.getByText("No catalogue apps are installed on this server yet.")).toBeTruthy();
  fireEvent.change(screen.getByLabelText("Search apps"), { target: { value: "tv" } });
  expect(screen.queryByText("Dozzle")).toBeNull();

  press("Install Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Install Sonarr" }));
  expect(panel.getByText(/Nothing special. It runs as a normal container/)).toBeTruthy();
  // The form starts with what the server would use, and only a change is sent.
  expect(((await panel.findByLabelText("Address people use to reach this server")) as HTMLInputElement).value).toBe("192.0.2.10");
  expect(panel.queryByRole("button", { name: "Install Sonarr on media" })).toBeNull(); // not before it is checked
  // A port that can't be one is caught in the form, before the server is asked.
  fireEvent.change(panel.getByLabelText("Web interface port"), { target: { value: "89x" } });
  press("Check on media");
  expect(panel.getByRole("alert").textContent).toBe("Enter a port from 1 to 65535.");
  expect(document.activeElement).toBe(panel.getByLabelText("Web interface port"));
  expect(sent(fetch, "/hosts/4/apps/sonarr/plan").at(-1)).toEqual({ mode: "install", values: {} });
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

test("brings the tile of a newly installed app into view", async () => {
  const answers: Record<string, [number, object]> = {
    ...base("manage"),
    "POST /hosts/4/apps/sonarr/plan": [200, plan(usual)],
    "POST /hosts/4/apps/sonarr/apply": [202, { ...job, action: "app-install", subject: "Sonarr" }],
  };
  serverAt(answers);
  const shown = vi.fn();
  vi.stubGlobal("scrollTo", vi.fn());
  const before = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = function (this: HTMLElement) {
    shown(this.textContent);
  };
  try {
    await openApps();
    press("Install Sonarr");
    await screen.findByRole("group", { name: "Install Sonarr" });
    press("Check on media");
    fireEvent.click(await screen.findByRole("button", { name: "Install Sonarr on media" }));
    await screen.findByText("Waiting for the server");
    shown.mockClear();
    // The server finishes, and the app is on its list.
    answers["GET /hosts/4/jobs"] = [200, { jobs: [{ ...job, action: "app-install", subject: "Sonarr", state: "ok", finishedAt: 1_800_000_060 }] }];
    answers["GET /hosts/4/apps"] = [
      200,
      { apps: [{ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1 }], outdated: [], access: [], folders: ["/mnt"] },
    ];
    const tile = (await screen.findByText("/opt/appdata/sonarr", {}, { timeout: 4500 })).closest("li");
    await vi.waitFor(() => expect(shown).toHaveBeenCalledWith(tile?.textContent));
    expect(tile?.className).toBe("target");
  } finally {
    HTMLElement.prototype.scrollIntoView = before;
  }
}, 8000);

test("offers to request an app, with the search as its name when nothing matches", async () => {
  serverAt(base("manage"));
  await openApps();
  const link = (name: string) => screen.getByRole("link", { name }).getAttribute("href");
  expect(link("Request an app")).toBe("https://github.com/ibracorp/ibramenu/issues/new?template=4-app-request.yml");
  fireEvent.change(screen.getByLabelText("Search apps"), { target: { value: " pi hole " } });
  expect(screen.getByText(/No apps match. Is one missing\?/)).toBeTruthy();
  expect(link("Request it on GitHub")).toBe("https://github.com/ibracorp/ibramenu/issues/new?template=4-app-request.yml&title=%5BApp%5D%20pi%20hole");
  expect(link("vote for an app others asked for")).toContain("label%3A%22app%20request%22");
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
  expect(screen.getByText("Nothing was changed. Fix the blocked items above, then check again.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Install Sonarr on media" })).toBeNull();
  fireEvent.change(screen.getByLabelText("Web interface port"), { target: { value: "8991" } });
  expect(screen.queryByText(/port 8989 is already in use/)).toBeNull();
});

test("shows special access with its reason, and how the server would allow it", async () => {
  serverAt({ ...base("manage"), "POST /hosts/4/apps/dozzle/plan": [422, { error: "refused" }] });
  await openApps();
  press("Install Dozzle");
  const panel = within(await screen.findByRole("group", { name: "Install Dozzle" }));
  expect(panel.getByText(/Controls Docker on the server, which amounts to full control of the server/)).toBeTruthy();
  expect(panel.getByText(/Dozzle reads the logs of the other containers/)).toBeTruthy();
  expect(panel.getByRole("note").textContent).toContain("ibramenu-agent allow app-access+=docker-socket");
});

test("a server that only lets IBRAMENU look offers no changes", async () => {
  serverAt(base("read-only", [{ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1, address: "http://192.0.2.10:8989/" }]));
  await openApps();
  await screen.findByText("Installed and running");
  expect(screen.getByRole("link", { name: "Open" }).getAttribute("href")).toBe("http://192.0.2.10:8989/");
  expect(screen.queryByRole("button", { name: "Install Dozzle" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Remove Sonarr" })).toBeNull();
  expect(screen.getByText(/Docker is read-only on this server/)).toBeTruthy();
});

test("removing keeps the data unless it is chosen, and deleting asks for the password", async () => {
  const fetch = serverAt({
    ...base("manage", [{ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1 }]),
    "POST /hosts/4/apps/sonarr/remove": [202, { ...job, action: "app-remove-data", subject: "Sonarr" }],
  });
  await openApps();
  press("Remove Sonarr");
  const ask = within(await screen.findByRole("group", { name: "Remove Sonarr" }));
  expect(ask.getByRole("button", { name: "Remove Sonarr, keep its data" })).toBeTruthy();
  expect(ask.queryByLabelText("Confirm with your password")).toBeNull();
  fireEvent.click(ask.getByLabelText("Also delete its data"));
  expect(ask.getByText(/permanently/)).toBeTruthy();
  fireEvent.change(ask.getByLabelText("Confirm with your password"), { target: { value: "secret words" } });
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
  expect(panel.getByRole("row", { name: /API_KEY Hidden from IBRAMENU 2/ })).toBeTruthy();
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
  expect(panel.getByRole("note").textContent).toContain("Nobody has run the Traefik recipe yet");
  expect(panel.getByText("A domain name managed by Cloudflare")).toBeTruthy();
  expect(panel.getByText(/can't run on the same server as Nginx Proxy Manager or SWAG/)).toBeTruthy();
});

const onServer = (more: object = {}) => ({ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1, ...more });
const before = { id: "20261228-070000", createdAt: 1_798_441_200, reason: "update", images: ["linuxserver/sonarr:4.0.19"], data: true, bytes: 1_300_000_000 };

test("an update to a newer version copies the data first, unless that is turned off", async () => {
  const fetch = serverAt({
    ...base("manage", [onServer({ updateReady: true })]),
    "POST /hosts/4/apps/sonarr/plan": [200, plan(usual, { mode: "update", images: ["linuxserver/sonarr:4.0.19 -> linuxserver/sonarr:4.0.20"] })],
    "POST /hosts/4/apps/sonarr/apply": [202, { ...job, action: "app-update", subject: "Sonarr" }],
  });
  await openApps();
  expect(screen.queryByRole("button", { name: "Undo update of Sonarr" })).toBeNull();
  press("Update Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Update or change Sonarr" }));
  expect(panel.getByText(/saves a restore point/)).toBeTruthy();
  const copy = panel.getByLabelText("Copy the app's data before the update") as HTMLInputElement;
  expect(copy.checked).toBe(true);
  press("Check on media");
  await panel.findByText(/4.0.19 -> linuxserver\/sonarr:4.0.20/);

  // Turning the copy off needs a new check, and says what is given up.
  fireEvent.click(copy);
  expect(panel.getByText(/the old version may not start with it/)).toBeTruthy();
  expect(panel.queryByRole("button", { name: "Update Sonarr on media" })).toBeNull();
  press("Check on media");
  fireEvent.click(await panel.findByRole("button", { name: "Update Sonarr on media" }));
  await screen.findByText("Waiting for the server");
  expect(sent(fetch, "/hosts/4/apps/sonarr/plan").slice(-2)).toEqual([
    { mode: "update", values: {} },
    { mode: "update", values: {}, skipData: true },
  ]);
  expect(sent(fetch, "/hosts/4/apps/sonarr/apply")).toEqual([{ mode: "update", recipe: "a".repeat(64), values: {}, skipData: true }]);
});

test("an update that waits for the server's agent says so", async () => {
  serverAt({
    ...base("manage", [onServer({ updateWaits: true })]),
    "GET /hosts/4/apps": [200, { apps: [onServer({ updateWaits: true })], outdated: ["sonarr"], access: [], folders: ["/mnt"] }],
  });
  await openApps();
  expect(await screen.findByText(/update available once the agent is updated/)).toBeTruthy();
  expect(screen.getByText(/Update the agent on the Linux servers page, then those apps can be installed and updated\./)).toBeTruthy();
  // The agent would refuse it, so the button doesn't offer it.
  expect(screen.queryByRole("button", { name: "Update Sonarr" })).toBeNull();
});

test("a change of settings alone offers no copy of the data", async () => {
  serverAt({ ...base("manage", [onServer()]), "POST /hosts/4/apps/sonarr/plan": [200, plan(usual, { mode: "update" })] });
  await openApps();
  press("Change Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Update or change Sonarr" }));
  expect(panel.queryByLabelText("Copy the app's data before the update")).toBeNull();
});

test("undoes an update from a restore point, after the password", async () => {
  const earlier = { ...before, id: "20261220-070000", createdAt: 1_797_750_000, images: ["linuxserver/sonarr:4.0.18"], data: false, bytes: 2048 };
  const fetch = serverAt({
    ...base("manage", [onServer({ points: [before, earlier] })]),
    "POST /hosts/4/apps/sonarr/undo": [202, { ...job, action: "app-undo", subject: "Sonarr" }],
  });
  await openApps();
  expect(screen.getByText(/2 restore points/)).toBeTruthy();
  press("Undo update of Sonarr");
  const ask = within(await screen.findByRole("group", { name: "Undo update of Sonarr" }));
  // The newest is chosen, and it says what is lost.
  const newest = ask.getByLabelText(/linuxserver\/sonarr:4.0.19, saved before the update on .* with a copy of the data \(1\.2 GiB\)/) as HTMLInputElement;
  expect(newest.checked).toBe(true);
  expect(ask.getByText(/Everything Sonarr has saved since then is replaced by the copy/)).toBeTruthy();
  fireEvent.click(ask.getByLabelText(/sonarr:4.0.18.*without the data/));
  expect(ask.getByText(/the data stays as it is now/)).toBeTruthy();
  fireEvent.click(newest);
  fireEvent.change(ask.getByLabelText("Confirm with your password"), { target: { value: "secret words" } });
  fireEvent.click(ask.getByRole("button", { name: "Undo the update of Sonarr" }));
  await screen.findByText("Waiting for the server");
  expect(sent(fetch, "/hosts/4/apps/sonarr/undo")).toEqual([{ point: "20261228-070000", password: "secret words" }]);
});

test("deletes a restore point, only with the password", async () => {
  const fetch = serverAt({
    ...base("manage", [onServer({ points: [before] })]),
    "POST /hosts/4/apps/sonarr/points/20261228-070000/remove": [202, { ...job, action: "app-point-remove", subject: "Sonarr" }],
  });
  await openApps();
  expect(screen.getByText(/1 restore point$/)).toBeTruthy();
  press("Undo update of Sonarr");
  const ask = within(await screen.findByRole("group", { name: "Undo update of Sonarr" }));
  fireEvent.click(ask.getByRole("button", { name: "Delete this restore point" }));
  expect(ask.getByRole("alert").textContent).toBe("Enter your password to delete a restore point.");
  fireEvent.change(ask.getByLabelText("Confirm with your password"), { target: { value: "secret words" } });
  fireEvent.click(ask.getByRole("button", { name: "Delete this restore point" }));
  await screen.findByText("Waiting for the server");
  expect(sent(fetch, "/hosts/4/apps/sonarr/points/20261228-070000/remove")).toEqual([{ password: "secret words" }]);
});

test("a server that only lets IBRAMENU look offers no undo", async () => {
  serverAt(base("read-only", [onServer({ points: [before] })]));
  await openApps();
  expect(screen.getByText(/1 restore point$/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Undo update of Sonarr" })).toBeNull();
});

const radarr = { ...sonarr, id: "radarr", name: "Radarr", summary: "Finds, downloads and organises films.", recipe: "c".repeat(64), memoryMb: 512 };
const bundles = [{ id: "media", name: "Media server", summary: "Watch and download.", apps: ["sonarr", "radarr", "dozzle"] }];
const appSet = (state: string, items: object[], more: object = {}) => ({
  id: 3, hostId: 4, hostName: "media", user: "Ada", state, startedAt: Math.floor(Date.now() / 1000) - 60, items, ...more,
});

test("installs a bundle of apps in one go, without the ones this server can't take", async () => {
  const fetch = serverAt({
    ...base("manage"),
    "GET /catalogue": [200, { apps: [dozzle, radarr, sonarr], bundles }],
    "POST /hosts/4/app-sets": [
      202,
      appSet("running", [
        { app: "radarr", name: "Radarr", state: "installing" },
        { app: "sonarr", name: "Sonarr", state: "waiting" },
      ]),
    ],
  });
  await openApps();
  press("Install several apps");
  const form = within(await screen.findByRole("group", { name: "Install several apps" }));
  // Dozzle needs access to Docker, which this server doesn't allow apps.
  expect((form.getByLabelText(/Dozzle/) as HTMLInputElement).disabled).toBe(true);
  // Nothing is ticked yet, and the box says so instead of asking the server.
  fireEvent.click(form.getByRole("button", { name: "Install 0 apps" }));
  expect((await form.findByRole("alert")).textContent).toBe("Tick at least one app, or pick a bundle.");
  expect(sent(fetch, "/hosts/4/app-sets")).toEqual([]);
  fireEvent.click(form.getByRole("button", { name: /Media server/ }));
  expect(form.getByRole("button", { name: /Media server/ }).textContent).toContain("Sonarr, Radarr");
  expect(form.getByText(/Together these apps recommend about 512 MiB of memory/)).toBeTruthy();
  fireEvent.click(form.getByRole("button", { name: "Install 2 apps" }));

  const panel = within(await screen.findByRole("group", { name: "Apps installed together" }));
  expect(panel.getByRole("heading").textContent).toBe("Installing: 0 of 2 apps done");
  expect(panel.getByRole("button", { name: "Stop after this app" })).toBeTruthy();
  expect(sent(fetch, "/hosts/4/app-sets")).toEqual([{ apps: [{ id: "radarr", recipe: "c".repeat(64) }, { id: "sonarr", recipe: "a".repeat(64) }] }]);
  expect(screen.queryByRole("group", { name: "Install several apps" })).toBeNull();
});

test("says which apps of a set were installed, which weren't and why, and offers them again", async () => {
  serverAt({
    ...base("manage", [{ id: "sonarr", name: "Sonarr", state: "installed", folder: "/opt/appdata/sonarr", containers: 1, running: 1 }]),
    "GET /catalogue": [200, { apps: [dozzle, radarr, sonarr], bundles }],
    "GET /hosts/4/app-sets": [
      200,
      {
        set: appSet(
          "partly",
          [
            { app: "sonarr", name: "Sonarr", state: "ok", detail: "Media folder: /mnt/media doesn't exist yet. It will be created." },
            { app: "radarr", name: "Radarr", state: "failed", detail: "Web interface port: port 7878 is already in use on this host. Choose another." },
          ],
          { detail: "Installed 1 of 2 apps. Not installed: Radarr. Each one below says why.", finishedAt: Math.floor(Date.now() / 1000) - 5 },
        ),
      },
    ],
  });
  await openApps();
  const panel = within(await screen.findByRole("group", { name: "Apps installed together" }));
  expect(panel.getByRole("heading").textContent).toBe("Some apps weren't installed");
  expect(panel.getByText("Installed 1 of 2 apps. Not installed: Radarr. Each one below says why.").className).toBe("bad");
  expect(panel.getByText(/port 7878 is already in use/)).toBeTruthy();
  expect(panel.getByText(/Open each new app now and set up its first account/)).toBeTruthy();
  expect(panel.queryByRole("button", { name: "Stop after this app" })).toBeNull();

  fireEvent.click(panel.getByRole("button", { name: "Choose the missing apps again" }));
  const form = within(await screen.findByRole("group", { name: "Install several apps" }));
  expect((form.getByLabelText(/Radarr/) as HTMLInputElement).checked).toBe(true);
  // What is on the server already can't be chosen again.
  expect((form.getByLabelText(/Sonarr/) as HTMLInputElement).disabled).toBe(true);
  expect(form.getByRole("button", { name: "Install 1 app" })).toBeTruthy();
});

test("someone who may not install apps isn't offered several at once", async () => {
  serverAt({ ...base("read-only"), "GET /catalogue": [200, { apps: [dozzle, radarr, sonarr], bundles }] });
  await openApps();
  expect(screen.queryByRole("button", { name: "Install several apps" })).toBeNull();
});

test("tells a public address from a private and a shared one, and says nothing it can't know", () => {
  for (const [address, reach] of [
    ["203.0.114.7", "public"],
    ["8.8.8.8", "public"],
    ["172.32.0.1", "public"],
    ["100.128.0.1", "public"],
    ["2a01:4f8:1:2::3", "public"],
    ["[2606:4700::1111]", "public"],
    ["10.1.2.3", "private"],
    ["172.16.0.9", "private"],
    ["172.31.255.255", "private"],
    ["192.168.1.20", "private"],
    ["fd12:3456::1", "private"],
    ["100.64.0.1", "shared"],
    ["100.101.102.103", "shared"],
    ["100.127.255.255", "shared"],
    ["127.0.0.1", "unknown"],
    ["169.254.10.1", "unknown"],
    ["192.0.2.10", "unknown"],
    ["2001:db8::1", "unknown"],
    ["fe80::1", "unknown"],
    ["::1", "unknown"],
    ["media.example.com", "unknown"],
    ["999.1.1.1", "unknown"],
    ["", "unknown"],
    [undefined, "unknown"],
  ] as const) {
    expect(reachOf(address), String(address)).toBe(reach);
  }
});

const ollama = {
  id: "ollama", name: "Ollama", summary: "Runs language models.", category: "ai", maintainers: ["Sycotix"], architectures: ["amd64"],
  recipe: "d".repeat(64), images: ["ollama/ollama:0.40"], hasWeb: false, inputs: [{ name: "WEB_PORT", type: "port", label: "Port", default: "11434" }],
  storage: [], access: [], published: true, start: "open", firstRun: "Ollama has no password, so keep its port inside your network.",
};
const at = (address: string) => [{ name: "HOST_ADDRESS", value: address, from: "default" }, { name: "WEB_PORT", value: "11434", from: "default" }];

async function checkOllamaAt(address: string) {
  serverAt({
    ...base("manage"),
    "GET /catalogue": [200, { apps: [ollama, { ...sonarr, published: true }] }],
    "POST /hosts/4/apps/ollama/plan": [200, plan(at(address), { app: "ollama" })],
    "POST /hosts/4/apps/sonarr/plan": [200, plan(at(address))],
  });
  await openApps();
}

test("shows what to do straight after installing, and warns when the server has a public address", async () => {
  await checkOllamaAt("203.0.114.7");
  press("Install Ollama");
  const panel = within(await screen.findByRole("group", { name: "Install Ollama" }));
  expect(panel.getByText(/Ollama has no password, so keep its port inside your network/).textContent).toContain("After installing.");
  expect(panel.queryByRole("note", { name: "Who can reach this" })).toBeNull(); // with the check, right above the button
  await panel.findByDisplayValue("203.0.114.7");
  press("Check on media");
  const note = await panel.findByRole("note", { name: "Who can reach this" });
  expect(note.className).toBe("reach bad");
  expect(note.textContent).toContain("Public address. 203.0.114.7 is an address on the internet, so anyone can reach Ollama as soon as it starts, unless a firewall in front of media blocks its port.");
  expect(note.textContent).toContain("such as ufw, doesn't stop ports that Docker opens");
  expect(note.textContent).toContain("No sign-in: Ollama");
});

test("on a public address, an app with its own sign-in is still said to be reachable", async () => {
  await checkOllamaAt("203.0.114.7");
  press("Install Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Install Sonarr" }));
  await panel.findByDisplayValue("203.0.114.7");
  press("Check on media");
  const note = await panel.findByRole("note", { name: "Who can reach this" });
  expect(note.textContent).toContain("anyone can reach Sonarr");
  expect(within(note).queryByRole("list")).toBeNull();
});

test("a private or shared address is never called safe, and the address typed into the form isn't the one that counts", async () => {
  await checkOllamaAt("192.168.1.20");
  press("Install Ollama");
  let panel = within(await screen.findByRole("group", { name: "Install Ollama" }));
  // Typing a public name for the links changes nothing about where the app is opened.
  fireEvent.change(await panel.findByDisplayValue("192.168.1.20"), { target: { value: "203.0.114.7" } });
  press("Check on media");
  let note = await panel.findByRole("note", { name: "Who can reach this" });
  expect(note.className).toBe("reach");
  expect(note.textContent).toContain("192.168.1.20 is a private address, so Ollama is open to everyone on your network.");
  expect(note.textContent).toContain("if your router forwards its port, or if media has a public IPv6 address, which IBRAMENU can't see yet");
  expect(note.textContent).not.toMatch(/safe|can't be reached|cannot be reached/i);
  // An app with its own sign-in on a private address gets no note at all.
  press("Close");
  press("Install Sonarr");
  panel = within(await screen.findByRole("group", { name: "Install Sonarr" }));
  await panel.findByDisplayValue("192.168.1.20");
  press("Check on media");
  await panel.findByText("Start the app");
  expect(panel.queryByRole("note", { name: "Who can reach this" })).toBeNull();

  cleanup();
  window.history.replaceState(null, "", "/");
  await checkOllamaAt("100.101.102.103");
  press("Install Ollama");
  panel = within(await screen.findByRole("group", { name: "Install Ollama" }));
  await panel.findByDisplayValue("100.101.102.103");
  press("Check on media");
  note = await panel.findByRole("note", { name: "Who can reach this" });
  expect(note.textContent).toContain("Shared address. 100.101.102.103 is in the range that Tailscale and some internet providers use, so everyone on that network can reach Ollama.");
  expect(note.textContent).toContain("which IBRAMENU can't see");
});

test("notes about moving to a newer version aren't shown at install", async () => {
  serverAt({
    ...base("manage"),
    "GET /catalogue": [200, { apps: [{ ...ollama, upgradeNotes: "Only for updates." }] }],
    "POST /hosts/4/apps/ollama/plan": [200, plan(at("10.0.0.5"), { app: "ollama" })],
  });
  await openApps();
  press("Install Ollama");
  const install = within(await screen.findByRole("group", { name: "Install Ollama" }));
  expect(install.getByText(/keep its port inside your network/)).toBeTruthy();
  expect(install.queryByText("Only for updates.")).toBeNull();
});

test("before several apps are installed, says who can reach them and which ones let a stranger in", async () => {
  const open = { published: true, start: "setup" };
  const fetch = serverAt({
    ...base("manage"),
    "GET /catalogue": [200, { apps: [dozzle, ollama, { ...radarr, ...open }, { ...sonarr, ...open }], bundles }],
    "POST /hosts/4/apps/ollama/plan": [200, plan(at("203.0.114.7"), { app: "ollama" })],
    "POST /hosts/4/apps/radarr/plan": [200, plan(at("203.0.114.7"), { app: "radarr" })],
  });
  await openApps();
  press("Install several apps");
  const form = within(await screen.findByRole("group", { name: "Install several apps" }));
  expect(form.queryByRole("note", { name: "Who can reach this" })).toBeNull(); // nothing is ticked yet
  fireEvent.click(form.getByRole("button", { name: /Media server/ }));
  fireEvent.click(form.getByLabelText(/Ollama/));
  const note = await form.findByRole("note", { name: "Who can reach this" });
  expect(note.className).toBe("reach bad");
  expect(note.textContent).toContain("203.0.114.7 is an address on the internet, so anyone can reach these apps as soon as they start, unless a firewall in front of media blocks their ports.");
  expect(note.textContent).toContain("No sign-in: Ollama");
  expect(note.textContent).toContain("First visitor becomes the administrator: Radarr, Sonarr");
  // The server is asked once, with a check that changes nothing.
  expect(fetch.mock.calls.filter(([path]) => String(path).endsWith("/plan")).length).toBe(1);
});

test("a set's form says so when it couldn't read the server's address, and each installed app says what to do first", async () => {
  serverAt({
    ...base("manage"),
    "GET /catalogue": [200, { apps: [ollama, radarr, sonarr], bundles }],
    "GET /hosts/4/app-sets": [
      200,
      {
        set: appSet("partly", [
          { app: "ollama", name: "Ollama", state: "ok", firstRun: "Ollama has no password, so keep its port inside your network." },
          { app: "radarr", name: "Radarr", state: "failed", detail: "Port 7878 is in use.", firstRun: "The first person to open Radarr sets it up." },
        ], { finishedAt: Math.floor(Date.now() / 1000) - 5 }),
      },
    ],
  });
  await openApps();
  const panel = within(await screen.findByRole("group", { name: "Apps installed together" }));
  expect(panel.getByText("Ollama has no password, so keep its port inside your network.")).toBeTruthy();
  expect(panel.queryByText("The first person to open Radarr sets it up.")).toBeNull(); // it wasn't installed

  fireEvent.click(panel.getByRole("button", { name: "Choose the missing apps again" }));
  const form = within(await screen.findByRole("group", { name: "Install several apps" }));
  fireEvent.click(form.getByLabelText(/Ollama/));
  // The check of Ollama has no answer here, as when the server doesn't answer.
  const note = await form.findByRole("note", { name: "Who can reach this" });
  expect(note.className).toBe("reach");
  expect(note.textContent).toContain("IBRAMENU couldn't read the address of media, so it can't tell whether the internet can reach it. If it can, so can Ollama.");
});

test("an app can be kept to one address of the server, or to the server itself", async () => {
  const fetch = serverAt({
    ...base("manage"),
    "GET /catalogue": [200, { apps: [dozzle, { ...sonarr, binds: true, published: true, start: "setup" }] }],
    "POST /hosts/4/apps/sonarr/plan": [200, plan([...usual, { name: "BIND_ADDRESS", from: "default" }], { addresses: ["8.8.4.4", "100.64.0.7"] })],
    "POST /hosts/4/apps/sonarr/apply": [202, { ...job, action: "app-install", subject: "Sonarr" }],
  });
  await openApps();
  press("Install Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Install Sonarr" }));
  const where = (await panel.findByLabelText("Where it can be opened from")) as HTMLSelectElement;
  await panel.findByRole("option", { name: "Only 100.64.0.7" });
  expect(where.value).toBe("");
  expect([...where.options].map((option) => option.text)).toEqual(["Every address of media", "Only 8.8.4.4", "Only 100.64.0.7", "Only media itself"]);
  expect(panel.getByText(/Sonarr answers on every address media has/)).toBeTruthy();

  // Nothing chosen, nothing sent.
  press("Check on media");
  await panel.findByText("Docker Compose 2.40 is installed.");
  expect(sent(fetch, "/hosts/4/apps/sonarr/plan").at(-1)).toEqual({ mode: "install", values: {} });

  // One address: the note about who can reach the app goes by that address.
  fireEvent.change(where, { target: { value: "8.8.4.4" } });
  expect(panel.getByText(/Sonarr only answers on 8.8.4.4/)).toBeTruthy();
  press("Check on media");
  expect((await panel.findByRole("note", { name: "Who can reach this" })).textContent).toContain("8.8.4.4 is an address on the internet");
  expect(sent(fetch, "/hosts/4/apps/sonarr/plan").at(-1)).toEqual({ mode: "install", values: { BIND_ADDRESS: "8.8.4.4" } });

  // The server itself: nobody else reaches it, so there is nothing to warn about.
  fireEvent.change(where, { target: { value: "127.0.0.1" } });
  expect(panel.getByText(/Other devices can't open Sonarr/)).toBeTruthy();
  press("Check on media");
  await panel.findByText("Docker Compose 2.40 is installed.");
  expect(panel.queryByRole("note", { name: "Who can reach this" })).toBeNull();
  press("Install Sonarr on media");
  await screen.findByText("Waiting for the server");
  expect(sent(fetch, "/hosts/4/apps/sonarr/apply")).toEqual([{ mode: "install", recipe: "a".repeat(64), values: { BIND_ADDRESS: "127.0.0.1" } }]);
});

test("an app on one address can be put back on every address", async () => {
  const fetch = serverAt({
    ...base("manage", [onServer({ bind: "100.64.0.7", values: { WEB_PORT: "8989" }, address: "http://100.64.0.7:8989/" })]),
    "GET /catalogue": [200, { apps: [dozzle, { ...sonarr, binds: true }] }],
    "POST /hosts/4/apps/sonarr/plan": [200, plan([{ name: "BIND_ADDRESS", value: "100.64.0.7", from: "kept" }, { name: "WEB_PORT", value: "8989", from: "kept" }, { name: "MEDIA_PATH", value: "/mnt/media", from: "kept" }], { mode: "update", addresses: ["192.0.2.10", "100.64.0.7"] })],
  });
  await openApps();
  expect(screen.getByText(/only on 100.64.0.7/)).toBeTruthy();
  press("Change Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Update or change Sonarr" }));
  const where = (await panel.findByLabelText("Where it can be opened from")) as HTMLSelectElement;
  await panel.findByRole("option", { name: "Only 192.0.2.10" });
  expect(where.value).toBe("100.64.0.7");
  fireEvent.change(where, { target: { value: "" } });
  press("Check on media");
  await panel.findByText("Docker Compose 2.40 is installed.");
  expect(sent(fetch, "/hosts/4/apps/sonarr/plan").at(-1)).toEqual({ mode: "update", values: { BIND_ADDRESS: "" } });
});

test("an app that uses the server's network has no address to choose", async () => {
  serverAt({ ...base("manage"), "POST /hosts/4/apps/sonarr/plan": [200, plan(usual)] });
  await openApps();
  press("Install Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Install Sonarr" }));
  await panel.findByLabelText("Address people use to reach this server");
  expect(panel.queryByLabelText("Where it can be opened from")).toBeNull();
});

test("an installed app keeps its first steps on its tile, and says when it only answers on the server", async () => {
  const recent = Math.floor(Date.now() / 1000) - 600;
  serverAt({
    ...base("manage", [onServer({ changedAt: recent, local: true, bind: "127.0.0.1" }), { id: "dozzle", name: "Dozzle", state: "installed", folder: "/opt/appdata/dozzle", containers: 1, running: 1, changedAt: 1_700_000_000, address: "http://192.0.2.10:8080/" }]),
    "GET /catalogue": [200, { apps: [{ ...dozzle, firstRun: "Dozzle has no sign-in and shows the logs of every container." }, { ...sonarr, binds: true, firstRun: "The first person to open Sonarr becomes its administrator." }] }],
  });
  await openApps();
  const fresh = screen.getByText("The first person to open Sonarr becomes its administrator.").closest("details");
  const old = screen.getByText("Dozzle has no sign-in and shows the logs of every container.").closest("details");
  // Open on the day of the install, and a click away after that.
  expect(fresh?.open).toBe(true);
  expect(old?.open).toBe(false);
  expect(screen.getAllByText("First steps")).toHaveLength(2);
  expect(screen.getByText(/only on this server/)).toBeTruthy();
  // An app that only answers on the server has no link to open.
  expect(screen.getAllByRole("link", { name: "Open" })).toHaveLength(1);
});

test("an app that is updated by hand says that schedules leave it alone", async () => {
  serverAt({
    ...base("manage", [onServer({ updateReady: true })]),
    "GET /catalogue": [200, { apps: [dozzle, { ...sonarr, upgradeNotes: "Sonarr must be upgraded one major version at a time.", updateByHand: true }] }],
    "POST /hosts/4/apps/sonarr/plan": [200, plan(usual, { mode: "update" })],
  });
  await openApps();
  press("Update Sonarr");
  const panel = within(await screen.findByRole("group", { name: "Update or change Sonarr" }));
  expect(panel.getByText(/one major version at a time. Scheduled app updates leave Sonarr to you for that reason./)).toBeTruthy();
});
