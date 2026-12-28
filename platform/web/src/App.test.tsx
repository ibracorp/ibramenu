import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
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

test("sets up the first account", async () => {
  const fetch = serverAnswers([200, { state: "setup" }], [200, signedIn]);
  render(<App />);
  await screen.findByRole("heading", { name: "Set up IBRAMENU" });
  type("Setup code", "ABCD-EFGH-IJKL");
  type("Name", "Ada");
  type("Password", "correct horse battery");
  type("Password again", "correct horse");
  press("Create account");
  expect((await screen.findByRole("alert")).textContent).toBe("The two passwords are not the same.");
  expect(fetch).toHaveBeenCalledTimes(1);

  type("Password again", "correct horse battery");
  press("Create account");
  expect(await screen.findByText("Ada")).toBeTruthy();
  const [path, options] = fetch.mock.calls[1] ?? [];
  expect(path).toBe("/api/v1/setup");
  expect(JSON.parse(String(options?.body))).toEqual({
    code: "ABCD-EFGH-IJKL",
    name: "Ada",
    password: "correct horse battery",
  });
});

test("signs in after a wrong password, and out again", async () => {
  serverAnswers(
    [200, { state: "signed-out" }],
    [403, { error: "The name or password is not right." }],
    [200, signedIn],
    [200, { state: "signed-out" }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  type("Name", "Ada");
  type("Password", "wrong");
  press("Sign in");
  expect((await screen.findByRole("alert")).textContent).toBe("The name or password is not right.");

  press("Sign in");
  expect(await screen.findByText("Version 1.2.3")).toBeTruthy();
  press("Sign out");
  expect(await screen.findByRole("heading", { name: "Sign in to IBRAMENU" })).toBeTruthy();
});

test("can try again when the server does not answer", async () => {
  serverAnswers();
  render(<App />);
  await screen.findByRole("button", { name: "Try again" });
  serverAnswers([200, signedIn]);
  press("Try again");
  expect(await screen.findByText("Ada")).toBeTruthy();
});
