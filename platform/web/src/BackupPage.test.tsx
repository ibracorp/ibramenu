import { cleanup, fireEvent, render, screen } from "@testing-library/react";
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
