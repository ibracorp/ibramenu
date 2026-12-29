import { cleanup, fireEvent, render, screen } from "@testing-library/react";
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

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
// An operator looks after their own sign-in like everyone else, and has no list of people to load.
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3", role: "operator" };

test("changes the password", async () => {
  window.history.pushState(null, "", "/account");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
    [403, { error: "The password is not right." }],
    [200, {}],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Account" });
  type("Current password", "correct horse battery");
  type("New password", "a much better password");
  type("Confirm new password", "a much better pasword");
  press("Change password");
  expect((await screen.findByRole("alert")).textContent).toBe("The two new passwords don't match.");
  expect(fetch).toHaveBeenCalledTimes(2);

  type("Confirm new password", "a much better password");
  press("Change password");
  expect((await screen.findByRole("alert")).textContent).toBe("The password is not right.");

  press("Change password");
  expect(await screen.findByText(/You've been signed out everywhere else\./)).toBeTruthy();
  const [path, options] = fetch.mock.calls[3] ?? [];
  expect(path).toBe("/api/v1/account/password");
  expect(JSON.parse(String(options?.body))).toEqual({
    current: "correct horse battery",
    new: "a much better password",
  });
  // The form is empty again, so the passwords do not stay on the screen.
  expect((screen.getByLabelText("Current password") as HTMLInputElement).value).toBe("");
});

const sent = (fetch: ReturnType<typeof serverAnswers>, call: number) => {
  const [path, options] = fetch.mock.calls[call] ?? [];
  return [options?.method, path, JSON.parse(String(options?.body))];
};

test("signs in with a two-factor code", async () => {
  // Home is at "/" and asks for its own answers; the last answer here is for the Proxmox page.
  window.history.pushState(null, "", "/proxmox");
  const fetch = serverAnswers(
    [200, { state: "signed-out" }],
    [200, { state: "code-needed" }],
    [403, { error: "That code is not right." }],
    [200, signedIn],
    [200, { connections: [] }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  type("Name", "Ada");
  type("Password", "correct horse battery");
  press("Sign in");
  await screen.findByRole("heading", { name: "Enter your code" });
  expect(screen.getByText(/recovery codes instead/)).toBeTruthy();
  type("Code from your authenticator app", "111111");
  press("Sign in");
  expect((await screen.findByRole("alert")).textContent).toBe("That code is not right.");

  type("Code from your authenticator app", "123456");
  press("Sign in");
  expect(await screen.findByText(/IBRAMENU 1\.2\.3/)).toBeTruthy();
  expect(sent(fetch, 1)).toEqual(["POST", "/api/v1/session", { name: "Ada", password: "correct horse battery" }]);
  expect(sent(fetch, 3)).toEqual([
    "POST",
    "/api/v1/session",
    { name: "Ada", password: "correct horse battery", code: "123456" },
  ]);
});

test("can go back from the code to the password", async () => {
  serverAnswers([200, { state: "signed-out" }], [200, { state: "code-needed" }]);
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  type("Name", "Ada");
  type("Password", "correct horse battery");
  press("Sign in");
  await screen.findByRole("heading", { name: "Enter your code" });
  press("Back");
  expect(screen.getByRole("heading", { name: "Sign in to IBRAMENU" })).toBeTruthy();
  expect((screen.getByLabelText("Password") as HTMLInputElement).value).toBe("");
});

test("turns two-factor codes on and shows the recovery codes once", async () => {
  window.history.pushState(null, "", "/account");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { twoFactor: false, recoveryCodesLeft: 0 }],
    [200, { secret: "JBSWY3DPEHPK3PXP", uri: "otpauth://totp/IBRAMENU:Ada?issuer=IBRAMENU&secret=JBSWY3DPEHPK3PXP" }],
    [403, { error: "That code is not right." }],
    [200, { recoveryCodes: ["AAAA-BBBB-CCCC", "DDDD-EEEE-FFFF"] }],
  );
  render(<App />);
  await screen.findByText(/Two-factor codes are off\./);
  type("Your password", "correct horse battery");
  press("Set up two-factor codes");

  expect(await screen.findByRole("img", { name: "QR code for your authenticator app" })).toBeTruthy();
  expect(screen.getByText("JBSW Y3DP EHPK 3PXP")).toBeTruthy();
  type("Code from the app", "111111");
  press("Turn on");
  expect((await screen.findByRole("alert")).textContent).toBe("That code is not right.");
  press("Turn on");

  expect((await screen.findByLabelText("Recovery codes")).textContent).toBe("AAAA-BBBB-CCCC\nDDDD-EEEE-FFFF");
  expect(sent(fetch, 2)).toEqual(["POST", "/api/v1/account/two-factor/setup", { password: "correct horse battery" }]);
  expect(sent(fetch, 4)).toEqual(["POST", "/api/v1/account/two-factor", { code: "111111" }]);

  press("I have saved them");
  expect(screen.queryByText("AAAA-BBBB-CCCC", { exact: false })).toBeNull();
  expect(screen.getByText(/Two-factor codes are on\. You have 2 recovery codes left\. Generate new ones/)).toBeTruthy();
});

test("makes new recovery codes and turns two-factor codes off", async () => {
  window.history.pushState(null, "", "/account");
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { twoFactor: true, recoveryCodesLeft: 9 }],
    [200, { recoveryCodes: ["GGGG-HHHH-JJJJ"] }],
    [200, {}],
  );
  render(<App />);
  await screen.findByText(/You have 9 recovery codes left\./);
  // The two forms ask for the same things: 0 is for new codes, 1 for turning it off.
  const typeIn = (label: string, form: number, value: string) =>
    fireEvent.change(screen.getAllByLabelText(label)[form]!, { target: { value } });
  typeIn("Your password", 0, "correct horse battery");
  typeIn("Code from the app", 0, "123456");
  press("Generate new recovery codes");
  expect((await screen.findByLabelText("Recovery codes")).textContent).toBe("GGGG-HHHH-JJJJ");
  expect(sent(fetch, 2)).toEqual([
    "POST",
    "/api/v1/account/recovery-codes",
    { password: "correct horse battery", code: "123456" },
  ]);

  press("I have saved them");
  typeIn("Your password", 1, "correct horse battery");
  typeIn("Code from the app", 1, "654321");
  press("Turn off two-factor codes");
  expect(await screen.findByText(/Two-factor codes are off\. You can remove IBRAMENU/)).toBeTruthy();
  expect(sent(fetch, 3)).toEqual([
    "POST",
    "/api/v1/account/two-factor/off",
    { password: "correct horse battery", code: "654321" },
  ]);
});
