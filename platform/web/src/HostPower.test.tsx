import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

const gib = 1024 ** 3;
const facts = {
  hostname: "semaphore", os: "Debian GNU/Linux 13 (trixie)", kernel: "6.12.0", arch: "amd64", virtualization: "lxc",
  uptimeSeconds: 345600, cpus: 2, load1: 0.1, memoryTotal: 2 * gib, memoryUsed: gib, diskTotal: 100 * gib, diskUsed: 10 * gib,
  rebootRequired: true,
};
const limits = { system: "read-only", services: "off", docker: "off" };
const guest = { connectionId: 1, node: "pve1", id: 1110, kind: "container", name: "semaphore", status: "running", canAct: true };
const server = (more: object = {}) => ({ id: 3, name: "semaphore", connected: true, lastSeen: 1798430000, agentVersion: "3.0.0", limits, facts, guest, ...more });
const job = (state: string, action = "reboot", detail?: string) => ({
  id: 9, user: "Ada", action, guestId: 1110, guestName: "semaphore", state, detail, startedAt: Math.floor(Date.now() / 1000),
  finishedAt: state === "running" ? 0 : Math.floor(Date.now() / 1000),
});

/** Answers by route, and notes what was asked. */
function site(routes: Record<string, () => [number, object]>, role = "admin") {
  const asked: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    const route = `${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`;
    asked.push(`${route} ${options?.body ?? ""}`.trim());
    const all: Record<string, () => [number, object]> = {
      "GET /session": () => [200, { state: "signed-in", name: "Ada", version: "1.2.3", role }],
      "GET /hosts/3/jobs": () => [200, { jobs: [] }],
      ...routes,
    };
    const next = all[route];
    if (!next) throw new TypeError(`no answer for ${route}`);
    const [status, body] = next();
    return new Response(JSON.stringify(body), { status });
  }));
  return asked;
}

test("a server that needs a reboot is rebooted from its tile, after a question", async () => {
  window.history.replaceState(null, "", "/linux");
  let state = "running";
  const asked = site({
    "GET /hosts": () => [200, { hosts: [server()] }],
    "POST /proxmox/1/guests/1110/actions": () => [202, job("running")],
    "GET /proxmox/1/jobs": () => [200, { jobs: [job(state)] }],
  });
  render(<App />);

  // The button stands beside the message that says why.
  fireEvent.click(await screen.findByRole("button", { name: "Reboot now: semaphore" }));
  expect(screen.getByText("Reboot semaphore?")).toBeTruthy();
  expect(screen.getByText(/Everything running on it is interrupted/)).toBeTruthy();
  // Nothing was asked of Proxmox yet, and Cancel leaves it at that.
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByText("Reboot semaphore?")).toBeNull();
  expect(asked.some((line) => line.startsWith("POST"))).toBe(false);

  // The tile's Power menu asks the same question.
  fireEvent.click(screen.getByRole("button", { name: "Power for semaphore" }));
  expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual(["Reboot", "Shut down"]);
  fireEvent.click(screen.getByRole("menuitem", { name: "Reboot" }));
  fireEvent.click(screen.getByRole("button", { name: "Yes, reboot semaphore" }));
  expect(await screen.findByText("Rebooting…")).toBeTruthy();
  expect(asked).toContain('POST /proxmox/1/guests/1110/actions {"action":"reboot"}');

  state = "ok";
  expect(await screen.findByText(/^Rebooted\./, undefined, { timeout: 4000 })).toBeTruthy();
});

test("Home's reboot issue opens the question, and a failure is shown", async () => {
  window.history.replaceState(null, "", "/linux/3/reboot");
  site({
    "GET /hosts": () => [200, { hosts: [server({ self: true })] }],
    "POST /proxmox/1/guests/1110/actions": () => [422, { error: "The action token lacks VM.PowerMgmt." }],
  });
  render(<App />);

  expect(await screen.findByText("Reboot semaphore?")).toBeTruthy();
  // IBRAMENU's own server gets a warning.
  expect(screen.getByText(/IBRAMENU runs on this server, so it goes offline too/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Yes, reboot semaphore" }));
  expect((await screen.findByRole("alert")).textContent).toBe("Couldn't reboot it: The action token lacks VM.PowerMgmt.");
  // A reload doesn't ask again.
  expect(window.location.pathname).toBe("/linux/3");
});

test("a server that is shut down can be started, and one without actions says how to get them", async () => {
  window.history.replaceState(null, "", "/linux");
  const asked = site({
    "GET /hosts": () => [200, {
      hosts: [
        server({ connected: false, guest: { ...guest, status: "stopped" } }),
        server({ id: 4, name: "plain", guest: { ...guest, id: 1111, canAct: false } }),
        server({ id: 5, name: "laptop", guest: undefined }),
      ],
    }],
    "GET /hosts/4/jobs": () => [200, { jobs: [] }],
    "GET /hosts/5/jobs": () => [200, { jobs: [] }],
    "POST /proxmox/1/guests/1110/actions": () => [202, job("running", "start")],
    "GET /proxmox/1/jobs": () => [200, { jobs: [job("running", "start")] }],
  });
  render(<App />);

  // Start needs no question. Reboot and Shut down aren't offered for a server that is off.
  fireEvent.click(await screen.findByRole("button", { name: "Start semaphore" }));
  await waitFor(() => expect(asked).toContain('POST /proxmox/1/guests/1110/actions {"action":"start"}'));
  expect(await screen.findByText("Starting…")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Power for semaphore" })).toBeNull();

  expect(screen.getByText(/To reboot it from here, turn on actions for its Proxmox server\./)).toBeTruthy();
  // Without an action token, or without a Proxmox guest, there is nothing to press.
  expect(screen.queryByRole("button", { name: /^(Reboot|Power for) (plain|laptop)/ })).toBeNull();
});

test("a viewer sees no power buttons", async () => {
  window.history.replaceState(null, "", "/linux/3/reboot");
  site({ "GET /hosts": () => [200, { hosts: [server()] }] }, "viewer");
  render(<App />);
  expect(await screen.findByText("Reboot needed")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Reboot|Power|Start/ })).toBeNull();
  expect(screen.queryByText("Reboot semaphore?")).toBeNull();
});

test("a server that isn't a Proxmox guest is rebooted through its agent", async () => {
  window.history.replaceState(null, "", "/linux");
  const manage = { system: "manage", services: "off", docker: "off" };
  let jobs: object[] = [];
  const asked = site({
    "GET /hosts": () => [200, {
      hosts: [
        server({ id: 5, name: "laptop", guest: undefined, limits: manage }),
        server({ id: 6, name: "nas", guest: undefined }),
      ],
    }],
    "GET /hosts/5/jobs": () => [200, { jobs }],
    "GET /hosts/6/jobs": () => [200, { jobs: [] }],
    "POST /hosts/5/power": () => {
      const job = { id: 12, hostId: 5, hostName: "laptop", user: "Ada", action: "shutdown", state: "queued", startedAt: Math.floor(Date.now() / 1000) };
      jobs = [job];
      return [202, job];
    },
  });
  render(<App />);

  // A server that only allows reading says how to change that.
  expect(await screen.findByText(/To reboot it from here, set "system" to "manage" in/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^(Reboot|Power for) nas/ })).toBeNull();

  // Shutting down a machine that IBRAMENU can't start again says so first.
  fireEvent.click(screen.getByRole("button", { name: "Power for laptop" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "Shut down" }));
  expect(screen.getByText("You can't start it again from IBRAMENU.")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Yes, shut down laptop" }));
  await waitFor(() => expect(asked).toContain('POST /hosts/5/power {"action":"shutdown"}'));
  // The tile's latest changes follow it.
  expect(await screen.findByText("Shut down")).toBeTruthy();
  expect(screen.getByText("Waiting for the server")).toBeTruthy();
});
