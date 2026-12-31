import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

/** Lets the server give these answers, in this order. A Response is given as it is. */
function serverAnswers(...answers: ([code: number, body: object] | Response)[]) {
  const fetch = vi.fn(async (_path: string, _options?: RequestInit) => {
    const next = answers.shift();
    if (!next) throw new TypeError("no connection");
    return next instanceof Response ? next : new Response(JSON.stringify(next[1]), { status: next[0] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const choose = (label: string, file: File) => fireEvent.change(screen.getByLabelText(label), { target: { files: [file] } });
// The test browser doesn't count a file chosen this way as filled in, so the form is sent directly.
const submit = (name: string) => fireEvent.submit(screen.getByRole("button", { name }).closest("form")!);
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };
const backupFile = () => new File(["IBRAMENU-BACKUP\n…"], "ibramenu-backup-2026-12-29-0700.ibramenu");

test("downloads a backup", async () => {
  window.history.pushState(null, "", "/backup");
  const saved = vi.fn((_file: Blob) => "blob:backup");
  vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: saved, revokeObjectURL: vi.fn() }));
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { available: true }],
    [200, { twoFactor: true, recoveryCodesLeft: 10 }],
    [403, { error: "Incorrect password." }],
    new Response("IBRAMENU-BACKUP\n…", {
      headers: { "Content-Disposition": 'attachment; filename="ibramenu-backup-2026-12-29-0700.ibramenu"' },
    }),
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Download a backup" });
  type("Backup password", "a backup password");
  type("Confirm backup password", "a backup pasword");
  type("Your IBRAMENU password", "correct horse battery");
  type("Two-factor code", "123456");
  press("Download backup");
  expect((await screen.findByRole("alert")).textContent).toBe("The two backup passwords don't match.");
  expect(fetch).toHaveBeenCalledTimes(3);

  type("Confirm backup password", "a backup password");
  press("Download backup");
  expect((await screen.findByRole("alert")).textContent).toBe("Incorrect password.");

  press("Download backup");
  expect(await screen.findByText(/Downloaded ibramenu-backup-2026-12-29-0700\.ibramenu\./)).toBeTruthy();
  const [path, options] = fetch.mock.calls[4] ?? [];
  expect(path).toBe("/api/v1/backup");
  expect(JSON.parse(String(options?.body))).toEqual({
    password: "correct horse battery",
    code: "123456",
    passphrase: "a backup password",
  });
  expect(saved).toHaveBeenCalledTimes(1);
  // The form is empty again, so the passwords do not stay on the screen.
  expect((screen.getByLabelText("Backup password") as HTMLInputElement).value).toBe("");
});

test("restores a backup and waits for the restart", async () => {
  window.history.pushState(null, "", "/backup");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { available: true }],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
    [422, { error: "Incorrect backup password, or the file is damaged." }],
    [200, { state: "restarting", version: "3.0.0-preview.2", created: 1798527600 }],
    [200, { status: "ok" }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Restore from a backup" });
  expect(screen.queryByLabelText("Two-factor code")).toBeNull();
  type("Password of that backup", "a backup password");
  type("Your current IBRAMENU password", "correct horse battery");
  fireEvent.click(screen.getByLabelText("Replace everything in this IBRAMENU with the backup"));
  choose("Backup file", backupFile());
  submit("Restore and restart");
  expect((await screen.findByRole("alert")).textContent).toBe("Incorrect backup password, or the file is damaged.");

  vi.useFakeTimers({ shouldAdvanceTime: true });
  submit("Restore and restart");
  expect(await screen.findByText(/IBRAMENU is restarting…/)).toBeTruthy();
  const [path, options] = fetch.mock.calls[4] ?? [];
  expect(path).toBe("/api/v1/restore");
  const form = options?.body as FormData;
  // The server reads the passwords before the file.
  expect([...form.keys()]).toEqual(["password", "code", "passphrase", "file"]);
  expect(form.get("password")).toBe("correct horse battery");
  expect(form.get("passphrase")).toBe("a backup password");

  await vi.advanceTimersByTimeAsync(5000);
  expect(await screen.findByText(/Sign in with the account from the backup\./)).toBeTruthy();
  expect(screen.getByRole("button", { name: "Go to sign-in" })).toBeTruthy();
});

test("restores a backup into a new installation", async () => {
  const fetch = serverAnswers([200, { state: "setup" }], [200, { state: "restarting", version: "3.0.0-preview.2", created: 1798527600 }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Set up IBRAMENU" });
  press("Restore from a backup instead");
  await screen.findByRole("heading", { name: "Restore IBRAMENU" });
  type("Setup code", "ABCD-EFGH-IJKL");
  choose("Backup file", backupFile());
  type("Backup password", "a backup password");
  submit("Restore and restart");
  expect(await screen.findByText(/IBRAMENU is restarting…/)).toBeTruthy();
  const [path, options] = fetch.mock.calls[1] ?? [];
  expect(path).toBe("/api/v1/setup/restore");
  const form = options?.body as FormData;
  expect([...form.keys()]).toEqual(["code", "passphrase", "file"]);
  expect(form.get("code")).toBe("ABCD-EFGH-IJKL");
});

test("is reached from the Account page", async () => {
  window.history.pushState(null, "", "/account");
  serverAnswers(
    [200, signedIn],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
    [200, { people: [] }],
    [200, { available: true }],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
  );
  render(<App />);
  fireEvent.click(await screen.findByRole("link", { name: "Back up or restore IBRAMENU" }));
  // Two pages load one after the other here, which can take a moment on a busy machine.
  expect(await screen.findByRole("heading", { name: "Download a backup" }, { timeout: 5000 })).toBeTruthy();
  // Backup is a tab of Settings, beside Account and Alerts.
  expect(screen.getByRole("link", { name: "Settings" }).getAttribute("aria-current")).toBe("page");
  expect(screen.getByRole("link", { name: "Backup" }).getAttribute("aria-current")).toBe("page");
  expect(screen.getByRole("link", { name: "Account" }).getAttribute("aria-current")).toBeNull();
});

test("says so when backups are not available", async () => {
  window.history.pushState(null, "", "/backup");
  serverAnswers([200, signedIn], [200, { available: false }], [200, { twoFactor: false, recoveryCodesLeft: 0 }]);
  render(<App />);
  expect(await screen.findByText("Backups aren't available here.")).toBeTruthy();
});

const scheduled = {
  enabled: true,
  days: [0, 1, 2, 3, 4, 5, 6],
  time: "02:30",
  zone: "Australia/Sydney",
  keep: 7,
  hasPassword: true,
  folder: "/var/lib/ibramenu/backups",
  sameDisk: true,
  nextDue: 1798731000,
  last: {
    at: 1798644600,
    ok: true,
    name: "ibramenu-backup-2026-12-30-0230.ibramenu",
  },
  copies: [
    {
      name: "ibramenu-backup-2026-12-30-0230.ibramenu",
      size: 20480,
      at: 1798644600,
    },
  ],
};

test("shows the scheduled backups, warns that they are on the same disk, and backs up now", async () => {
  window.history.pushState(null, "", "/backup");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { available: true, scheduled }],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
    [
      200,
      {
        available: true,
        scheduled: {
          ...scheduled,
          last: { at: 1798700000, ok: false, detail: "The disk is full." },
        },
      },
    ],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Scheduled backups" });
  expect(
    screen.getByText("Every day at 02:30 (Australia/Sydney)"),
  ).toBeTruthy();
  expect(screen.getByText("Keeps 7")).toBeTruthy();
  expect(
    screen.getByText("These backups are on the same disk as IBRAMENU."),
  ).toBeTruthy();
  expect(screen.getByText("/var/lib/ibramenu/backups")).toBeTruthy();
  const download = screen.getByRole("link", {
    name: "Download ibramenu-backup-2026-12-30-0230.ibramenu",
  });
  expect(download.getAttribute("href")).toBe(
    "/api/v1/backup/saved/ibramenu-backup-2026-12-30-0230.ibramenu",
  );
  // The form stays closed while a plan is saved.
  expect(screen.queryByLabelText("Backups to keep")).toBeNull();

  await act(async () => {});
  press("Back up now");
  expect((await screen.findByRole("alert")).textContent).toBe(
    "The last backup wasn't saved. The disk is full.",
  );
  const [path, options] = fetch.mock.calls[3] ?? [];
  expect(path).toBe("/api/v1/backup/schedule/run");
  expect(options?.method).toBe("POST");
});

test("sets up scheduled backups", async () => {
  window.history.pushState(null, "", "/backup");
  const fresh = {
    ...scheduled,
    enabled: false,
    hasPassword: false,
    nextDue: undefined,
    last: undefined,
    copies: [],
    sameDisk: false,
    zone: "",
  };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { available: true, scheduled: fresh }],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
    [403, { error: "Incorrect password." }],
    [
      200,
      {
        available: true,
        scheduled: {
          ...scheduled,
          days: [1, 2, 3, 4, 5, 6],
          keep: 3,
          copies: [],
        },
      },
    ],
  );
  render(<App />);
  // The form is open until a plan has been saved, and there is nothing to back up with yet.
  await screen.findByLabelText("Backups to keep");
  expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
  expect(
    screen.getByText(/They only help if that disk isn't in the same machine\./),
  ).toBeTruthy();
  await act(async () => {});
  fireEvent.click(screen.getByLabelText("Sunday"));
  type("Backups to keep", "3");
  type("Time zone", "Australia/Sydney");
  type("Password for scheduled backups", "a backup password");
  type("Confirm that password", "another password");
  fireEvent.change(screen.getAllByLabelText("Your IBRAMENU password")[0]!, {
    target: { value: "correct horse battery" },
  });
  const save = () =>
    fireEvent.submit(
      screen.getByRole("button", { name: "Save and turn on" }).closest("form")!,
    );
  save();
  expect((await screen.findByRole("alert")).textContent).toBe(
    "The two backup passwords don't match.",
  );
  type("Confirm that password", "a backup password");
  save();
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Incorrect password.",
  );
  save();
  expect(
    await screen.findByText(
      "Monday, Tuesday, Wednesday, Thursday, Friday and Saturday at 02:30 (Australia/Sydney)",
    ),
  ).toBeTruthy();
  expect(screen.queryByLabelText("Backups to keep")).toBeNull();
  const [path, options] = fetch.mock.calls[4] ?? [];
  expect(path).toBe("/api/v1/backup/schedule");
  expect(options?.method).toBe("PUT");
  expect(JSON.parse(String(options?.body))).toEqual({
    enabled: true,
    days: [1, 2, 3, 4, 5, 6],
    time: "02:30",
    zone: "Australia/Sydney",
    keep: 3,
    password: "correct horse battery",
    code: "",
    passphrase: "a backup password",
  });
});
