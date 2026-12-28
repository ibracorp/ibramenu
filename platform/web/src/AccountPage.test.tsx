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
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };

test("changes the password", async () => {
  window.history.pushState(null, "", "/account");
  const fetch = serverAnswers([200, signedIn], [403, { error: "The password is not right." }], [200, {}]);
  render(<App />);
  await screen.findByRole("heading", { name: "Account" });
  type("Current password", "correct horse battery");
  type("New password", "a much better password");
  type("New password again", "a much better pasword");
  press("Change password");
  expect((await screen.findByRole("alert")).textContent).toBe("The two new passwords are not the same.");
  expect(fetch).toHaveBeenCalledTimes(1);

  type("New password again", "a much better password");
  press("Change password");
  expect((await screen.findByRole("alert")).textContent).toBe("The password is not right.");

  press("Change password");
  expect((await screen.findByRole("status")).textContent).toContain("You are signed out everywhere else.");
  const [path, options] = fetch.mock.calls[2] ?? [];
  expect(path).toBe("/api/v1/account/password");
  expect(JSON.parse(String(options?.body))).toEqual({
    current: "correct horse battery",
    new: "a much better password",
  });
  // The form is empty again, so the passwords do not stay on the screen.
  expect((screen.getByLabelText("Current password") as HTMLInputElement).value).toBe("");
});
