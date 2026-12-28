import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { daysText, resultText, scopeText, windowText } from "./MaintenancePage";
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
  await screen.findByText("No schedule yet. Add one below.");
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
  expect(screen.queryByRole("button", { name: "Run Sunday patch now" })).toBeNull();

  press("Turn on Sunday patch");
  expect(screen.getByText(/installs updates automatically, with nobody watching/)).toBeTruthy();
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
  await screen.findByRole("button", { name: "Run Nightly now" });
  press("Run Nightly now");
  await screen.findByText(/Last run, .*: 2 things need attention\./);
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/schedules/7/run", {}]);

  const table = within(screen.getByRole("region", { name: "Latest results" }));
  expect(table.getByText("Automatic")).toBeTruthy();
  press("Last report of Nightly");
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

  // A problem is shown on the schedule's own card.
  press("Run Every night now");
  expect((await screen.findByRole("alert")).textContent).toBe("This schedule is running right now. Wait until it has finished.");

  press("Remove Every night");
  expect(screen.getByText("Remove the schedule Every night? Its results stay in the list below.")).toBeTruthy();
  expect(fetch).toHaveBeenCalledTimes(7);
  press("Yes, remove");
  await screen.findByText("No schedule yet. Add one below.");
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
  expect(windowText(120)).toBe("2 hours");
  expect(windowText(45)).toBe("45 minutes");
});
