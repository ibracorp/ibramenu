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
  const fetch = serverAnswers([200, { state: "setup" }], [200, signedIn], [200, { connections: [] }]);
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
    [200, { connections: [] }],
    [200, { state: "signed-out" }],
  );
  render(<App />);
  await screen.findByRole("heading", { name: "Sign in to IBRAMENU" });
  type("Name", "Ada");
  type("Password", "wrong");
  press("Sign in");
  expect((await screen.findByRole("alert")).textContent).toBe("The name or password is not right.");

  press("Sign in");
  expect(await screen.findByText(/IBRAMENU 1\.2\.3/)).toBeTruthy();
  press("Sign out");
  expect(await screen.findByRole("heading", { name: "Sign in to IBRAMENU" })).toBeTruthy();
});

test("can try again when the server does not answer", async () => {
  serverAnswers();
  render(<App />);
  await screen.findByRole("button", { name: "Try again" });
  serverAnswers([200, signedIn], [200, { connections: [] }]);
  press("Try again");
  expect(await screen.findByText("Ada")).toBeTruthy();
});

test("connects a Proxmox server after confirming its certificate and rights", async () => {
  const connection = { id: 1, address: "https://pve.example.net:8006", tokenId: "ibramenu@pve!ibramenu", version: "8.4.1" };
  const fetch = serverAnswers(
    [200, signedIn],
    [200, { connections: [] }],
    [200, { state: "confirm-certificate", fingerprint: "AB:CD" }],
    [200, { state: "confirm-rights", rights: ["VM.PowerMgmt"] }],
    [200, { state: "connected", connection }],
    [200, { connections: [connection] }],
  );
  render(<App />);
  await screen.findByText("No Proxmox server is connected yet.");
  type("Address", "pve.example.net");
  type("Token ID", "ibramenu@pve!ibramenu");
  type("Secret", "my-secret");
  press("Connect");

  expect(await screen.findByText("AB:CD")).toBeTruthy();
  press("Yes, this is my server");
  expect(await screen.findByText("VM.PowerMgmt")).toBeTruthy();
  press("Connect anyway");
  expect(await screen.findByText("Connected, Proxmox VE 8.4.1")).toBeTruthy();

  const sent = fetch.mock.calls.slice(2, 5).map(([, options]) => JSON.parse(String(options?.body)));
  const typed = { address: "pve.example.net", tokenId: "ibramenu@pve!ibramenu", secret: "my-secret" };
  expect(sent).toEqual([typed, { ...typed, fingerprint: "AB:CD" }, { ...typed, fingerprint: "AB:CD", allowChanges: true }]);
  expect((screen.getByLabelText("Secret") as HTMLInputElement).value).toBe("");
});

test("keeps what was typed when the certificate is not confirmed", async () => {
  serverAnswers([200, signedIn], [200, { connections: [] }], [200, { state: "confirm-certificate", fingerprint: "AB:CD" }]);
  render(<App />);
  await screen.findByText("No Proxmox server is connected yet.");
  type("Address", "pve.example.net");
  type("Token ID", "ibramenu@pve!ibramenu");
  type("Secret", "my-secret");
  press("Connect");
  await screen.findByText("AB:CD");
  press("Cancel");
  expect(screen.queryByText("AB:CD")).toBeNull();
  expect((screen.getByLabelText("Address") as HTMLInputElement).value).toBe("pve.example.net");
});

test("shows a server that does not answer, and removes it", async () => {
  const connection = { id: 7, address: "https://pve.example.net:8006", tokenId: "a@pve!b", problem: "Could not reach it." };
  const fetch = serverAnswers([200, signedIn], [200, { connections: [connection] }], [200, {}], [200, { connections: [] }]);
  render(<App />);
  expect(await screen.findByText("Could not reach it.")).toBeTruthy();
  press("Remove pve.example.net:8006");
  press("Yes, remove pve.example.net:8006");
  expect(await screen.findByText("No Proxmox server is connected yet.")).toBeTruthy();
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/proxmox/7");
  expect(fetch.mock.calls[2]?.[1]?.method).toBe("DELETE");
});
