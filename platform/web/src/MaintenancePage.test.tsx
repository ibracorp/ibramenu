import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { daysText, keepText, resultText, scopeText, windowText } from "./MaintenancePage";
import type { Maintenance, Schedule, ScheduleRun } from "./api";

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

const sent = (fetch: ReturnType<typeof serverAnswers>, call: number) => {
  const [path, options] = fetch.mock.calls[call] ?? [];
  return [options?.method, path, options?.body ? JSON.parse(String(options.body)) : undefined];
};
const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };

const servers = [
  { id: 1, name: "alpha", canPatch: true },
  { id: 2, name: "beta", canPatch: false },
];
const nightly: Schedule = {
  id: 7,
  name: "Nightly",
  kind: "check",
  enabled: true,
  days: [1, 2, 3, 4, 5],
  time: "03:30",
  zone: "Australia/Sydney",
  checks: ["health", "updates"],
  allServers: false,
  servers: [2],
  nextDue: 1798475400,
};
const run: ScheduleRun = {
  id: 3,
  scheduleId: 7,
  scheduleName: "Nightly",
  kind: "check",
  startedBy: "schedule",
  dueAt: 1798389000,
  startedAt: 1798389000,
  finishedAt: 1798389004,
  state: "attention",
  detail: "2 things need attention.",
  attention: 2,
};
const empty: Maintenance = { schedules: [], runs: [], servers };

test("adds a scheduled check", async () => {
  window.history.pushState(null, "", "/maintenance");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, empty],
    [422, { error: "Choose at least one day of the week." }],
    [200, nightly],
    [200, { ...empty, schedules: [nightly] }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Maintenance" });
  expect(screen.getByRole("link", { name: "Maintenance" }).getAttribute("aria-current")).toBe("page");
  await screen.findByText("No schedule yet. Add one with the buttons above.");
  expect(screen.getByText("Nothing has run yet.")).toBeTruthy();
  // It says plainly that a check changes nothing.
  expect(screen.getByText(/they never change a server/)).toBeTruthy();

  press("Add a scheduled check");
  type("Name", "Nightly");
  fireEvent.click(screen.getByLabelText(/^Docker/));
  fireEvent.click(screen.getByLabelText(/^Proxmox/));
  // The servers are listed once "every server" is not wanted.
  expect(screen.queryByLabelText("beta")).toBeNull();
  fireEvent.click(screen.getByLabelText(/Every Linux server/));
  fireEvent.click(screen.getByLabelText("beta"));
  fireEvent.click(screen.getByLabelText("Saturday"));
  fireEvent.click(screen.getByLabelText("Sunday"));
  type("Time of day", "03:30");
  type("Time zone", "Australia/Sydney");
  press("Add schedule");
  expect((await screen.findByRole("alert")).textContent).toBe("Choose at least one day of the week.");

  press("Add schedule");
  await screen.findByText("Checks health, updates on beta. Monday to Friday at 03:30 (Australia/Sydney).");
  expect(sent(fetch, 3)).toEqual([
    "POST",
    "/api/v1/schedules",
    {
      name: "Nightly",
      kind: "check",
      enabled: true,
      days: [1, 2, 3, 4, 5],
      time: "03:30",
      zone: "Australia/Sydney",
      checks: ["health", "updates"],
      allServers: false,
      servers: [2],
    },
  ]);
  expect(screen.getByText(/^On\. Next run: /)).toBeTruthy();
  // The form closes once the schedule is saved.
  expect(screen.queryByLabelText("Name")).toBeNull();
});

const sunday: Schedule = {
  id: 9,
  name: "Sunday patch",
  kind: "patch",
  enabled: false,
  days: [0],
  time: "03:00",
  zone: "Australia/Sydney",
  checks: [],
  allServers: false,
  servers: [2, 1],
  windowMinutes: 180,
  securityOnly: true,
};

test("adds a patch window, which stays off until the password turns it on", async () => {
  window.history.pushState(null, "", "/maintenance");
  const on = { ...sunday, enabled: true, nextDue: 1798905600 };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, empty],
    [200, sunday],
    [200, { ...empty, schedules: [sunday] }],
    [403, { error: "The password is not right." }],
    [200, on],
    [200, { ...empty, schedules: [on] }],
  );
  render(<App />);
  await screen.findByRole("button", { name: "Add a patch window" });
  press("Add a patch window");
  // It says what it will do before anything is saved, and has no switch to turn it on.
  expect(screen.getByText(/It never reboots a\s+server/)).toBeTruthy();
  expect(screen.getByText(/It's saved turned off\./)).toBeTruthy();
  expect(screen.queryByLabelText(/On: run it/)).toBeNull();
  expect(screen.queryByLabelText(/^Health/)).toBeNull();
  type("Name", "Sunday patch");
  fireEvent.click(screen.getByLabelText(/Every Linux server that allows changes/));
  // A server that does not allow changes is marked, and the order of ticking is the order of patching.
  fireEvent.click(screen.getByLabelText(/^beta \(system access is read-only/));
  fireEvent.click(screen.getByLabelText("alpha"));
  expect(screen.getByText(/They're patched in the order you ticked them: beta, then alpha\./)).toBeTruthy();
  expect((screen.getByLabelText("Security updates only") as HTMLInputElement).checked).toBe(true);
  type("Window", "180");
  press("Add patch window");
  await screen.findByText(
    "Installs security updates on beta, then alpha. Sunday at 03:00 (Australia/Sydney), for up to 3 hours.",
  );
  expect(sent(fetch, 2)).toEqual([
    "POST",
    "/api/v1/schedules",
    {
      name: "Sunday patch",
      kind: "patch",
      enabled: false,
      days: [0],
      time: "03:00",
      zone: expect.any(String),
      checks: [],
      allServers: false,
      servers: [2, 1],
      windowMinutes: 180,
      securityOnly: true,
    },
  ]);
  expect(screen.getByText("Off. Nothing is installed until you turn it on.")).toBeTruthy();
  // Updates are only installed in the window, so there is nothing to run now.
  expect(screen.queryByRole("button", { name: "Run now: Sunday patch" })).toBeNull();

  press("Turn on Sunday patch");
  expect(screen.getByText(/installs updates unattended/)).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(4);
  type("Confirm with your password", "wrong");
  press("Yes, turn it on");
  expect((await screen.findByRole("alert")).textContent).toBe("The password is not right.");
  type("Confirm with your password", "correct horse battery");
  press("Yes, turn it on");
  await screen.findByText(/^On\. Next run: /);
  expect(sent(fetch, 5)).toEqual(["POST", "/api/v1/schedules/9/enabled", { enabled: true, password: "correct horse battery" }]);
  expect(screen.queryByLabelText("Confirm with your password")).toBeNull();
});

const safe: Schedule = {
  id: 11,
  name: "Safe updates",
  kind: "workflow",
  enabled: false,
  days: [0],
  time: "03:00",
  zone: "Australia/Sydney",
  checks: ["health", "updates"],
  allServers: false,
  servers: [1],
  securityOnly: true,
  steps: ["snapshot", "patch", "check"],
  keepSnapshots: 3,
};

test("adds a workflow, which needs the password to run and to be turned on", async () => {
  window.history.pushState(null, "", "/maintenance");
  const guests = { ...empty, servers: [{ ...servers[0], guest: "alpha-vm (100)" }, servers[1]] };
  const started: ScheduleRun = { ...run, id: 4, scheduleId: 11, scheduleName: "Safe updates", kind: "workflow", startedBy: "Ada", state: "running", detail: "Step 1 of 3: taking snapshots" };
  const done: ScheduleRun = { ...started, state: "ok", detail: "1 snapshot taken. Updates installed on 1 server." };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, guests],
    [200, safe],
    [200, { ...guests, schedules: [safe] }],
    [403, { error: "Incorrect password." }],
    [202, started],
    [200, { ...guests, schedules: [{ ...safe, lastRun: started }], runs: [started] }],
    [200, { ...guests, schedules: [{ ...safe, lastRun: done }], runs: [done] }],
    [200, { ...safe, enabled: true, nextDue: 1798905600 }],
    [200, { ...guests, schedules: [{ ...safe, enabled: true, nextDue: 1798905600, lastRun: done }], runs: [done] }],
  );
  render(<App />);
  await screen.findByRole("button", { name: "Add a workflow" });
  press("Add a workflow");
  // It says what it will do before anything is saved, and has no switch to turn it on.
  expect(screen.getByText(/A server whose snapshot can't be taken gets no updates, and the other servers carry on\./)).toBeTruthy();
  expect(screen.getByText(/It's saved turned off, and you can run it by hand at any time\./)).toBeTruthy();
  expect(screen.queryByLabelText(/On: run it/)).toBeNull();
  // The steps are shown as a chain that ends with the report.
  const chain = () => within(screen.getAllByRole("list", { name: "Steps" })[0] as HTMLElement).getAllByRole("listitem").map((item) => item.textContent);
  expect(chain()).toEqual(["Snapshot", "Install updates", "Check", "Report"]);
  // A workflow follows its Linux servers, so Proxmox is not among its checks.
  expect(screen.queryByLabelText(/^Proxmox/)).toBeNull();
  fireEvent.click(screen.getByLabelText(/^Docker/));
  type("Name", "Safe updates");
  type("Snapshots to keep", "3");
  fireEvent.click(screen.getByLabelText(/Every Linux server that allows changes/));
  // A server that can't be snapshotted or patched says so.
  expect(screen.getByLabelText(/^beta \(system access is read-only right now\) \(not a guest on a connected Proxmox server/)).toBeTruthy();
  fireEvent.click(screen.getByLabelText("alpha"));
  press("Add workflow");
  await screen.findByText(/^On alpha: takes a snapshot in Proxmox, installs security updates, then checks health, updates\. Sunday at 03:00/);
  expect(sent(fetch, 2)).toEqual([
    "POST",
    "/api/v1/schedules",
    {
      name: "Safe updates",
      kind: "workflow",
      enabled: false,
      days: [0],
      time: "03:00",
      zone: expect.any(String),
      checks: ["health", "updates"],
      allServers: false,
      servers: [1],
      securityOnly: true,
      steps: ["snapshot", "patch", "check"],
      keepSnapshots: 3,
      protect: "snapshot",
    },
  ]);
  expect(screen.getByText(/It keeps its latest 3 snapshots of each server and deletes its older ones\./)).toBeTruthy();
  expect(screen.getByText("Off. It only runs when you press Run now.")).toBeTruthy();
  expect(chain()).toEqual(["Snapshot", "Install updates", "Check", "Report"]);

  // Running it changes servers, so it asks first, and for the password.
  press("Run now: Safe updates");
  expect(screen.getByRole("group", { name: "Run Safe updates now?" }).textContent).toContain("Run Safe updates now? It starts right away and changes your servers");
  expect(fetch).toHaveBeenCalledTimes(4);
  type("Confirm with your password", "wrong");
  press("Yes, run it now");
  expect((await screen.findByRole("alert")).textContent).toBe("Incorrect password.");
  type("Confirm with your password", "correct horse battery");
  press("Yes, run it now");
  // While it runs, the page says which step it is at.
  expect((await screen.findAllByText(/Step 1 of 3: taking snapshots…/)).length).toBe(2);
  expect(sent(fetch, 5)).toEqual(["POST", "/api/v1/schedules/11/run", { password: "correct horse battery" }]);
  expect(screen.queryByLabelText("Confirm with your password")).toBeNull();
  expect((await screen.findAllByText(/1 snapshot taken\. Updates installed on 1 server\./, undefined, { timeout: 4000 })).length).toBe(2);

  press("Turn on Safe updates");
  expect(screen.getByRole("group", { name: "Turn on Safe updates?" }).textContent).toContain("it runs unattended");
  type("Confirm with your password", "correct horse battery");
  press("Yes, turn it on");
  await screen.findByText(/^On\. Next run: /);
  expect(sent(fetch, 8)).toEqual(["POST", "/api/v1/schedules/11/enabled", { enabled: true, password: "correct horse battery" }]);
});

test("leaves out what a workflow's missing steps would need", async () => {
  window.history.pushState(null, "", "/maintenance");
  const fetch = serverAnswers([200, signedIn], [200, empty], [200, safe], [200, empty]);
  render(<App />);
  await screen.findByRole("button", { name: "Add a workflow" });
  press("Add a workflow");
  type("Name", "Snapshot and check");
  fireEvent.click(screen.getByLabelText(/^Install updates/));
  expect(screen.queryByLabelText("Security updates only")).toBeNull();
  // Without updates, a server that only lets IBRAMENU look is fine.
  expect(screen.getByLabelText(/^Every Linux server, including any you add later/)).toBeTruthy();
  // No server here is a guest, and the form says so before the first run.
  expect(screen.getByText("Not a guest on a connected Proxmox server, so skipped: alpha, beta.")).toBeTruthy();
  press("Add workflow");
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(4));
  expect(sent(fetch, 2)[2]).toMatchObject({ steps: ["snapshot", "check"], securityOnly: false, keepSnapshots: 2, checks: ["health", "updates", "docker"] });
});

test("app updates can be a step, or a workflow of their own", async () => {
  window.history.pushState(null, "", "/maintenance");
  const apps: Schedule = { ...safe, id: 12, name: "App updates", steps: ["apps"], checks: [], allServers: true, servers: [], securityOnly: false, keepSnapshots: 0 };
  const fetch = serverAnswers([200, signedIn], [200, empty], [200, apps], [200, { ...empty, schedules: [apps] }]);
  render(<App />);
  await screen.findByRole("button", { name: "Add a workflow" });
  press("Add a workflow");
  // A new workflow doesn't update apps until that is chosen.
  const chain = () => within(screen.getAllByRole("list", { name: "Steps" })[0] as HTMLElement).getAllByRole("listitem").map((item) => item.textContent);
  expect((screen.getByLabelText(/^Update apps/) as HTMLInputElement).checked).toBe(false);
  expect(screen.getByText(/An app update saves a restore point first, so you can undo it on the Apps page\./)).toBeTruthy();
  fireEvent.click(screen.getByLabelText(/^Update apps/));
  expect(chain()).toEqual(["Snapshot", "Install updates", "Update apps", "Check", "Report"]);
  // Alone, it needs nothing of the other steps.
  for (const step of [/^Snapshot or backup/, /^Install updates/, /^Check \(/]) fireEvent.click(screen.getByLabelText(step));
  expect(chain()).toEqual(["Update apps", "Report"]);
  expect(screen.queryByLabelText("Security updates only")).toBeNull();
  type("Name", "App updates");
  press("Add workflow");
  await screen.findByText(/^On every Linux server: updates apps\. Sunday at 03:00/);
  expect(sent(fetch, 2)[2]).toMatchObject({ kind: "workflow", steps: ["apps"], checks: [], securityOnly: false, keepSnapshots: 0, enabled: false });
  expect(sent(fetch, 2)[2]).not.toHaveProperty("protect");
});

test("runs a check now and shows its report", async () => {
  window.history.pushState(null, "", "/maintenance");
  const withRun = { ...empty, schedules: [{ ...nightly, lastRun: run }], runs: [run] };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { ...empty, schedules: [nightly] }],
    [202, { ...run, state: "running" }],
    [200, withRun],
    [
      200,
      {
        ...run,
        report: {
          systems: [
            {
              kind: "linux",
              name: "beta",
              findings: [
                { level: "attention", check: "health", text: "Its disk is 95% full, with 5.0 GB free." },
                { level: "ok", check: "health", text: "No service has failed." },
                { level: "attention", check: "updates", text: "2 updates are waiting, 1 of them a security update." },
              ],
            },
          ],
        },
      },
    ],
  );
  render(<App />);
  await screen.findByRole("button", { name: "Run now: Nightly" });
  press("Run now: Nightly");
  await screen.findByText(/Last run, .*: 2 things need attention\./);
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/schedules/7/run", {}]);

  const table = within(screen.getByRole("region", { name: "Latest results" }));
  expect(table.getByText("Automatic")).toBeTruthy();
  press("View report: last run of Nightly");
  const report = within(await screen.findByRole("group", { name: "Report" }));
  await report.findByText("Servers checked");
  expect(sent(fetch, 4)).toEqual(["GET", "/api/v1/schedule-runs/3", undefined]);
  // What needs attention comes first, under the name of the server.
  expect(report.getByRole("button", { name: "Needs attention (1)" }).getAttribute("aria-pressed")).toBe("true");
  expect(report.getAllByRole("listitem").map((item) => item.textContent)).toEqual([
    "beta Linux serverNeeds attention: Its disk is 95% full, with 5.0 GB free.Needs attention: 2 updates are waiting, 1 of them a security update.",
    "Needs attention: Its disk is 95% full, with 5.0 GB free.",
    "Needs attention: 2 updates are waiting, 1 of them a security update.",
  ]);
  fireEvent.click(report.getByRole("button", { name: "Close" }));
  expect(screen.queryByRole("group", { name: "Report" })).toBeNull();
});

test("turns a schedule off, changes it and removes it", async () => {
  window.history.pushState(null, "", "/maintenance");
  const off = { ...nightly, enabled: false, nextDue: undefined };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { ...empty, schedules: [nightly] }],
    [200, off],
    [200, { ...empty, schedules: [off] }],
    [200, { ...off, name: "Every night" }],
    [200, { ...empty, schedules: [{ ...off, name: "Every night" }] }],
    [409, { error: "This schedule is running right now. Wait until it has finished." }],
    [200, {}],
    [200, empty],
  );
  render(<App />);
  await screen.findByRole("button", { name: "Turn off Nightly" });
  press("Turn off Nightly");
  await screen.findByText("Off. It only runs when you press Run now.");
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/schedules/7/enabled", { enabled: false }]);

  press("Change Nightly");
  const card = within(screen.getByRole("button", { name: "Change Nightly" }).closest("li")!);
  fireEvent.change(card.getByLabelText("Name"), { target: { value: "Every night" } });
  fireEvent.click(card.getByRole("button", { name: "Save changes" }));
  await screen.findByRole("button", { name: "Change Every night" });
  const [method, path, body] = sent(fetch, 4);
  expect([method, path]).toEqual(["PUT", "/api/v1/schedules/7"]);
  expect(body).toMatchObject({ name: "Every night", enabled: false, servers: [2], days: [1, 2, 3, 4, 5] });
  // The form closes once the change is saved.
  expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  // And the card says so, under the button that was pressed.
  const after = within(screen.getByRole("button", { name: "Change Every night" }).closest("li")!);
  expect((await after.findByRole("status")).textContent).toBe("Changes saved.");

  // A problem is shown on the schedule's own card.
  press("Run now: Every night");
  expect((await screen.findByRole("alert")).textContent).toBe("This schedule is running right now. Wait until it has finished.");

  // A card asks one thing at a time: the remove question closes the form that Change opened.
  press("Change Every night");
  expect(screen.getByRole("button", { name: "Save changes" })).toBeTruthy();
  press("Remove Every night");
  expect(screen.getByRole("group", { name: "Remove the schedule Every night?" }).textContent).toContain("Remove the schedule Every night? Its results stay in the list below.");
  expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(7);
  press("Yes, remove");
  await screen.findByText("No schedule yet. Add one with the buttons above.");
  expect(sent(fetch, 7)).toEqual(["DELETE", "/api/v1/schedules/7", undefined]);
});

test("says when and what in words", () => {
  expect(daysText([0, 1, 2, 3, 4, 5, 6])).toBe("Every day");
  expect(daysText([5, 1, 3, 2, 4])).toBe("Monday to Friday");
  expect(daysText([0, 6])).toBe("Saturday and Sunday");
  expect(daysText([0])).toBe("Sunday");
  expect(daysText([0, 1, 3])).toBe("Monday, Wednesday and Sunday");
  expect(scopeText({ ...nightly, allServers: true, checks: ["health", "docker", "proxmox"] }, servers)).toBe(
    "Checks health, docker, proxmox on every Linux server",
  );
  expect(scopeText({ ...nightly, checks: ["proxmox"] }, servers)).toBe("Checks proxmox");
  expect(scopeText({ ...nightly, servers: [1, 9] }, servers)).toBe("Checks health, updates on alpha, a server that was removed");
  expect(resultText({ ...run, state: "running", detail: undefined })).toBe("Checking now…");
  expect(resultText({ ...run, state: "skipped", detail: "Skipped, because the previous run was still in progress." })).toBe(
    "Skipped. Skipped, because the previous run was still in progress.",
  );
  expect(resultText({ ...run, state: "failed", detail: undefined })).toBe("Failed");
  expect(resultText({ ...run, kind: "patch", state: "running", detail: undefined })).toBe("Installing updates now…");
  expect(resultText({ ...run, kind: "patch", state: "missed", detail: "Nothing was installed." })).toBe("Missed. Nothing was installed.");
  expect(scopeText({ ...sunday, allServers: true, securityOnly: false }, servers)).toBe(
    "Installs all pending updates on every Linux server that allows changes, in alphabetical order",
  );
  expect(scopeText({ ...safe, allServers: true, securityOnly: false, steps: ["patch", "check"], checks: ["docker"] }, servers)).toBe(
    "On every Linux server: installs all pending updates, then checks docker",
  );
  expect(resultText({ ...run, kind: "workflow", state: "running", detail: "Step 2 of 3: installing updates" })).toBe("Step 2 of 3: installing updates…");
  expect(resultText({ ...run, kind: "workflow", state: "running", detail: undefined })).toBe("Running now…");
  expect(keepText(1)).toBe("It keeps its latest snapshot of each server and deletes its older ones.");
  expect(windowText(120)).toBe("2 hours");
  expect(windowText(45)).toBe("45 minutes");
});

test("warns before anything runs about a server that can't be snapshotted", async () => {
  const why = "Proxmox can't take snapshots of this container. Move its disk, or remove the bind mount.";
  const data = {
    ...empty,
    schedules: [safe],
    servers: [{ ...servers[0], guest: "alpha-ct (1002)", noSnapshot: why }, servers[1]],
  };
  window.history.pushState(null, "", "/maintenance");
  serverAnswers([200, signedIn], [200, data]);
  render(<App />);
  // On the workflow's card, with the reason and the way out.
  const note = await screen.findByRole("note");
  expect(note.textContent).toContain("alpha can't be snapshotted, so this workflow will skip it and install nothing there.");
  expect(note.textContent).toContain(why);
  expect(note.textContent).toContain("Or change this workflow to take a backup where Proxmox can't take a snapshot");
});

test("offers a backup for servers that can't be snapshotted", async () => {
  window.history.pushState(null, "", "/maintenance");
  const data = {
    ...empty,
    backupStorages: ["backups", "pbs"],
    servers: [{ ...servers[0], guest: "alpha-ct (1002)", noSnapshot: "Proxmox can't take snapshots of this container." }, servers[1]],
  };
  const backedUp: Schedule = { ...safe, allServers: true, servers: [], protect: "either", backupStorage: "pbs" };
  const fetch = serverAnswers([200, signedIn], [200, data], [200, backedUp], [200, { ...data, schedules: [backedUp] }]);
  render(<App />);
  await screen.findByRole("button", { name: "Add a workflow" });
  press("Add a workflow");
  type("Name", "Safe updates");
  // With snapshots only, it warns that alpha would be skipped, and points at the way out.
  expect(screen.getByRole("note").textContent).toContain("alpha can't be snapshotted, so this workflow will skip it");
  expect(screen.queryByLabelText("Storage for the backups")).toBeNull();
  type("Before anything is changed, take", "either");
  expect(screen.queryByRole("note")).toBeNull();
  expect(screen.getByText(/IBRAMENU never deletes a backup, so every run adds one for each server\./)).toBeTruthy();
  type("Storage for the backups", "pbs");
  press("Add workflow");
  await screen.findByText(/takes a snapshot in Proxmox \(or a backup to pbs where it can't\)/);
  expect(sent(fetch, 2)[2]).toMatchObject({ protect: "either", backupStorage: "pbs", keepSnapshots: 2 });
  const chain = within(screen.getAllByRole("list", { name: "Steps" })[0] as HTMLElement).getAllByRole("listitem").map((item) => item.textContent);
  expect(chain).toEqual(["Snapshot or backup", "Install updates", "Check", "Report"]);
  expect(screen.getByText(/It never deletes a backup\./)).toBeTruthy();
});

test("says when a schedule's chosen servers were all removed", async () => {
  const orphan: Schedule = { ...nightly, enabled: false, servers: [], nextDue: undefined, noServers: true };
  window.history.pushState(null, "", "/maintenance");
  serverAnswers([200, signedIn], [200, { ...empty, schedules: [orphan] }]);
  render(<App />);
  const note = await screen.findByRole("note");
  expect(note.textContent).toBe(
    "Off. The servers chosen for it were removed from IBRAMENU, so it has nothing to run on. Press Change to choose its servers, then turn it on again.",
  );
  expect(screen.getByText(/Checks health, updates on no server\./)).toBeTruthy();
});
