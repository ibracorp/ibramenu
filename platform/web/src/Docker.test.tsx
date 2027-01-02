import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { containerState, formatPort } from "./DockerPanel";
import type { Container } from "./api";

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
const host = (docker: string) => ({
  id: 4, name: "media", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0",
  limits: { system: "off", services: "off", docker },
});
const idWeb = "a".repeat(64);
const idDb = "b".repeat(64);
const idAlone = "c".repeat(64);
const facts = {
  installed: true, running: true, version: "27.3.1", storageDriver: "overlay2", compose: "2.29.7",
  containers: 3, containersRunning: 2, images: 4,
};
const containers = [
  { id: idDb, name: "demo-db-1", image: "postgres:17", state: "running", status: "Up 3 hours (healthy)", health: "healthy", created: 100, project: "demo", service: "db", projectFiles: "/opt/demo/compose.yaml" },
  {
    id: idWeb, name: "demo-web-1", image: "nginx:1.27", state: "running", status: "Up 3 hours (unhealthy)", health: "unhealthy", created: 200,
    project: "demo", service: "web", ports: [{ hostIp: "0.0.0.0", public: 8080, private: 80, type: "tcp" }, { private: 443, type: "tcp" }],
  },
  { id: idAlone, name: "alone", image: "busybox:1.36", state: "exited", status: "Exited (1) 2 minutes ago", created: 300 },
];
const digest = `sha256:${"2".repeat(64)}`;
const job = { id: 9, hostId: 4, hostName: "media", user: "Ada", state: "queued", startedAt: 1_800_000_000 };

const base = (docker: string): Record<string, [number, object]> => ({
  "GET /session": [200, signedIn],
  "GET /hosts": [200, { hosts: [host(docker)] }],
  "GET /hosts/4/docker": [200, { facts, containers }],
  "GET /hosts/4/jobs": [200, { jobs: [] }],
});

async function openDocker() {
  window.history.replaceState(null, "", "/linux");
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Docker on media");
  await screen.findByText(/Docker 27.3.1, Compose 2.29.7, storage driver overlay2. 2 of 3 containers are running./);
}

test("says what state a container is in", () => {
  const state = (c: Partial<Container>) => containerState({ id: "", name: "", image: "", created: 0, status: "", state: "running", ...c });
  expect(state({ health: "healthy" })).toEqual({ words: "Running, healthy", tone: "good" });
  expect(state({})).toEqual({ words: "Running", tone: "good" });
  expect(state({ health: "unhealthy" }).tone).toBe("bad");
  expect(state({ health: "starting" }).tone).toBeUndefined();
  expect(state({ state: "exited", status: "Exited (0) 3 days ago" })).toEqual({ words: "Stopped" });
  expect(state({ state: "exited", status: "Exited (137) 3 days ago" })).toEqual({ words: "Stopped with an error (code 137)", tone: "bad" });
  expect(state({ state: "restarting" }).tone).toBe("bad");
  expect(formatPort({ hostIp: "::", public: 8080, private: 80, type: "tcp" })).toBe("[::]:8080 to 80/tcp");
  expect(formatPort({ private: 443, type: "tcp" })).toBe("443/tcp (not published)");
});

test("shows the Compose projects and containers of a Linux server", async () => {
  const fetch = serverAt({
    ...base("read-only"),
    [`GET /hosts/4/docker/containers/${idWeb}`]: [200, {
      ...containers[1], exitCode: 0, restarts: 7, restartPolicy: "unless-stopped", failingChecks: 4, healthOutput: "connection refused",
      dockerSocket: true, startedAt: "2026-01-02T03:04:06Z",
      mounts: [{ type: "bind", source: "/var/run/docker.sock", destination: "/var/run/docker.sock" }],
      attachments: [{ network: "demo_default", ip: "172.20.0.2" }],
    }],
    [`GET /hosts/4/docker/containers/${idAlone}/log?lines=200`]: [200, { id: idAlone, text: "2026-01-02T03:04:05Z boom\n", cut: false }],
  });
  await openDocker();
  expect(screen.getByText("2 containers need attention: demo-web-1, alone.").className).toBe("bad");

  const project = within(screen.getByRole("group", { name: "Compose project demo" }));
  const rows = project.getAllByRole("row").slice(1).map((row) => Array.from(row.children).slice(0, 4).map((cell) => cell.textContent));
  expect(rows).toEqual([
    ["demo-db-1", "Running, healthy", "postgres:17", ""],
    ["demo-web-1", "Running, but failing its health check", "nginx:1.27", "0.0.0.0:8080 to 80/tcp"],
  ]);
  expect(project.getByText("/opt/demo/compose.yaml")).toBeTruthy();
  const alone = within(screen.getByRole("group", { name: "Containers without a Compose project" }));
  expect(alone.getByText("Stopped with an error (code 1)").className).toBe("bad");

  // A server that only lets IBRAMENU look offers no changes.
  expect(screen.queryByRole("button", { name: /^(Start|Stop|Restart) / })).toBeNull();
  expect(screen.getByText(/Docker is read-only on this server/)).toBeTruthy();

  press("Details of demo-web-1");
  await screen.findByRole("heading", { name: "Details of demo-web-1" });
  expect(screen.getByText(/has failed 4 times in a row. Last output: connection refused/)).toBeTruthy();
  expect(screen.getByText(/can reach the server's Docker socket/).className).toBe("bad");
  expect(screen.getByText("demo_default (172.20.0.2)")).toBeTruthy();
  expect(screen.getByText(/environment and command aren't shown/)).toBeTruthy();

  press("Log of alone");
  expect((await screen.findByLabelText("Log of alone", { selector: "pre" })).textContent).toBe("2026-01-02T03:04:05Z boom\n");
  expect(screen.queryByRole("heading", { name: "Details of demo-web-1" })).toBeNull();
  expect(fetch.mock.calls.every(([, options]) => !options?.method || options.method === "GET")).toBe(true);
});

test("says when a server has no Docker", async () => {
  serverAt({ ...base("read-only"), "GET /hosts/4/docker": [200, { facts: { installed: false, running: false, containers: 0, containersRunning: 0, images: 0 }, containers: [] }] });
  window.history.replaceState(null, "", "/linux");
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Docker on media");
  expect(await screen.findByText(/Docker isn't installed on this server/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Images" })).toBeNull();
});

test("offers no Docker for a server that keeps it to itself", async () => {
  serverAt(base("off"));
  window.history.replaceState(null, "", "/linux");
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  expect(screen.queryByRole("button", { name: "Docker on media" })).toBeNull();
});

test("stops a container and restarts a project after asking", async () => {
  const fetch = serverAt({
    ...base("manage"),
    [`POST /hosts/4/docker/containers/${idWeb}/actions`]: [202, { ...job, action: "docker-stop", subject: "demo-web-1", state: "ok" }],
    "POST /hosts/4/docker/projects/demo/actions": [202, { ...job, id: 10, action: "docker-project-restart", subject: "demo", state: "ok" }],
  });
  await openDocker();
  // A stopped container can be started, a running one restarted or stopped.
  expect(screen.getByRole("button", { name: "Start alone" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Stop alone" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Start demo-web-1" })).toBeNull();

  press("Stop demo-web-1");
  expect(screen.getByText(/Stop demo-web-1 on media\? .* Nothing is deleted\./)).toBeTruthy();
  expect(fetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  press("Yes, stop");
  await screen.findByText("Stop container demo-web-1");
  const sent = fetch.mock.calls.find(([path]) => path.endsWith(`/containers/${idWeb}/actions`));
  expect(JSON.parse(String(sent?.[1]?.body))).toEqual({ action: "stop" });

  press("Restart project demo");
  expect(screen.getByText(/Restart every container in the Compose project demo on media\?/)).toBeTruthy();
  press("Yes, restart");
  await screen.findByText("Restart project demo");
});

test("checks for image updates and updates a project's approved images", async () => {
  const fetch = serverAt({
    ...base("manage"),
    "GET /hosts/4/docker/image-updates": [200, {
      images: [
        { image: "nginx:1.27", state: "update", digest, containers: ["demo-web-1"], projects: ["demo"] },
        { image: "busybox:1.36", state: "unknown", detail: "It was built on this server.", containers: ["alone"], projects: [] },
        { image: "postgres:17", state: "current", containers: ["demo-db-1"], projects: ["demo"] },
      ],
    }],
    "POST /hosts/4/docker/projects/demo/update": [202, { ...job, action: "docker-project-update", subject: "demo: nginx:1.27" }],
    "GET /hosts/4/docker/images": [200, { images: [{ id: "sha256:abcdef0123456789", size: 3 * 2 ** 30, created: 1_700_000_000 }, { id: "sha256:1", tags: ["nginx:1.27"], size: 2 ** 20, created: 0, usedBy: ["demo-web-1"] }] }],
  });
  await openDocker();
  press("Check for image updates");
  expect((await screen.findByText(/One image has an update\./)).textContent).toContain("Nothing was downloaded or changed.");
  const rows = within(screen.getByRole("table", { name: "Image updates" })).getAllByRole("row").slice(1).map((row) => row.children[1]?.textContent);
  expect(rows).toEqual(["Update available", "Unknown. It was built on this server.", "Up to date"]);

  press("Update the images of demo");
  expect(screen.getByText(/Update nginx:1.27 in the Compose project demo on media\?/)).toBeTruthy();
  expect(fetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  press("Yes, update");
  await screen.findByText("Update images in demo: nginx:1.27");
  const sent = fetch.mock.calls.find(([path]) => path.endsWith("/projects/demo/update"));
  // Exactly what the check found, by its content.
  expect(JSON.parse(String(sent?.[1]?.body))).toEqual({ images: [{ image: "nginx:1.27", digest }] });

  press("Images");
  const images = within(await screen.findByRole("table", { name: "Images" })).getAllByRole("row").slice(1);
  expect(Array.from(images[0]?.children ?? []).map((cell) => cell.textContent).filter((_, i) => i !== 2)).toEqual(["No name (abcdef012345)", "3.0 GiB", "Nothing"]);
  expect(images[1]?.children[3]?.textContent).toBe("demo-web-1");
});

test("removes the images that nothing uses, after showing which", async () => {
  const unused = "sha256:" + "a".repeat(64);
  const fetch = serverAt({
    ...base("manage"),
    "GET /hosts/4/docker/images": [200, {
      images: [
        { id: unused, tags: ["nginx:1.25"], size: 2 ** 30, created: 0 },
        { id: "sha256:" + "b".repeat(64), tags: ["nginx:1.27"], size: 2 ** 20, created: 0, usedBy: ["demo-web-1"] },
        { id: "sha256:" + "c".repeat(64), tags: ["louislam/uptime-kuma:1"], size: 2 ** 20, created: 0, keptFor: "uptime-kuma" },
      ],
    }],
    "POST /hosts/4/docker/images/remove": [202, { ...job, action: "docker-images-remove", subject: "1 unused image" }],
  });
  await openDocker();
  press("Images");
  expect((await screen.findByText(/One image isn't used by any container/)).textContent).toContain("1.0 GiB");
  expect(screen.getByText("Kept to undo an update of uptime-kuma")).toBeTruthy();
  press("Remove unused images");
  expect(screen.getByText("Remove this unused image from media?")).toBeTruthy();
  expect(screen.getByText("No container and no volume is touched. An image that something needs later is downloaded again.")).toBeTruthy();
  expect(screen.getByText("nginx:1.25, 1.0 GiB")).toBeTruthy();
  expect(fetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  press("Yes, remove");
  await screen.findByText("Remove 1 unused image");
  const sent = fetch.mock.calls.find(([path]) => path.endsWith("/docker/images/remove"));
  expect(JSON.parse(String(sent?.[1]?.body))).toEqual({ ids: [unused] });
});

test("offers no removal of images where Docker is read-only", async () => {
  serverAt({
    ...base("read-only"),
    "GET /hosts/4/docker/images": [200, { images: [{ id: "sha256:" + "a".repeat(64), tags: ["nginx:1.25"], size: 2 ** 30, created: 0 }] }],
  });
  await openDocker();
  press("Images");
  await screen.findByText(/One image isn't used by any container/);
  expect(screen.queryByText("Remove unused images")).toBeNull();
});

test("updates no images on a server without the Compose plugin", async () => {
  serverAt({
    ...base("manage"),
    "GET /hosts/4/docker": [200, { facts: { ...facts, compose: undefined }, containers }],
    "GET /hosts/4/docker/image-updates": [200, { images: [{ image: "nginx:1.27", state: "update", digest, containers: ["demo-web-1"], projects: ["demo"] }] }],
  });
  window.history.replaceState(null, "", "/linux");
  render(<App />);
  await screen.findByText("Connected, agent 3.0.0");
  press("Docker on media");
  await screen.findByText(/no Compose plugin/);
  press("Check for image updates");
  expect(await screen.findByText(/has no Compose plugin, so images can't be updated from here/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Update the images of demo" })).toBeNull();
});

test("containers can be searched and filtered across Compose projects", async () => {
  serverAt(base("read"));
  await openDocker();
  const rows = () => screen.getAllByRole("rowheader").map((cell) => cell.textContent);
  expect(rows()).toEqual(["demo-db-1", "demo-web-1", "alone"]);

  // The search also looks at the image and the project.
  const box = screen.getByRole("searchbox", { name: "Search by name, image or project" });
  fireEvent.change(box, { target: { value: "NGINX" } });
  expect(rows()).toEqual(["demo-web-1"]);
  expect(screen.getByText("Showing 1 of 3")).toBeTruthy();
  fireEvent.change(box, { target: { value: "demo" } });
  expect(rows()).toEqual(["demo-db-1", "demo-web-1"]);
  fireEvent.change(box, { target: { value: "" } });

  press("Stopped (1)");
  expect(rows()).toEqual(["alone"]);
  // A project with no container left to show isn't listed.
  expect(screen.queryByRole("group", { name: "Compose project demo" })).toBeNull();
  press("Needs attention (2)");
  expect(rows()).toEqual(["demo-web-1", "alone"]);

  fireEvent.change(box, { target: { value: "nothing like this" } });
  expect(screen.getByText(/No containers match/)).toBeTruthy();
  press("Clear the search");
  expect(rows()).toEqual(["demo-db-1", "demo-web-1", "alone"]);
});
