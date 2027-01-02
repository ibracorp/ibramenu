import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
});

const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };
const changed = {
  id: 1, address: "https://pve.example.net:8006", tokenId: "ibramenu@pve!ibramenu", fingerprint: "AA:00", certChanged: true,
  problem: "This server's certificate isn't the one you confirmed.",
};
const seen = { fingerprint: "BB:11", trusted: false, changed: true, was: "AA:00" };

/** Answers each request by its method and path. A list is used up one answer at a time, and its last answer stays. */
function serve(answers: Record<string, [number, object][]>) {
  const fetch = vi.fn(async (path: string, options?: RequestInit) => {
    const list = answers[`${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`];
    if (!list?.length) return new Response(JSON.stringify({ error: "Not found." }), { status: 404 });
    const next = list.length > 1 ? list.shift()! : list[0]!;
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

test("a Proxmox server with a new certificate is confirmed where it is listed", async () => {
  window.history.pushState(null, "", "/proxmox");
  const fetch = serve({
    "GET /session": [[200, signedIn]],
    "GET /proxmox": [[200, { connections: [changed] }], [200, { connections: [{ ...changed, certChanged: undefined, problem: undefined, fingerprint: "BB:11", version: "9.3.1" }] }]],
    "GET /proxmox/1/certificate": [[200, seen]],
    "POST /proxmox/1/certificate": [[403, { error: "Incorrect password." }], [200, {}]],
  });
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Confirm the new certificate" }));
  expect(await screen.findByText("Is this still your server?")).toBeTruthy();
  expect(screen.getByText("BB:11")).toBeTruthy();
  expect(screen.getByText(/pve-ssl\.pem under your node, System, Certificates/)).toBeTruthy();
  fireEvent.change(screen.getByLabelText("Your password"), { target: { value: "wrong" } });
  fireEvent.click(screen.getByRole("button", { name: "Yes, this is my server" }));
  expect((await screen.findByRole("alert")).textContent).toBe("Incorrect password.");
  fireEvent.change(screen.getByLabelText("Your password"), { target: { value: "correct horse battery" } });
  fireEvent.click(screen.getByRole("button", { name: "Yes, this is my server" }));
  expect(await screen.findByText("Connected, Proxmox VE 9.3.1")).toBeTruthy();
  const sent = fetch.mock.calls.filter(([path, options]) => path === "/api/v1/proxmox/1/certificate" && options?.method === "POST");
  expect(JSON.parse(String(sent[1]?.[1]?.body))).toEqual({ fingerprint: "BB:11", password: "correct horse battery" });
  expect(screen.queryByRole("button", { name: "Confirm the new certificate" })).toBeNull();
});

test("a certificate the system trusts needs no comparing, and only an administrator is asked", async () => {
  window.history.pushState(null, "", "/backup-server");
  serve({
    "GET /session": [[200, signedIn]],
    "GET /backup-servers": [[200, { connections: [{ ...changed, address: "https://pbs.example.net:8007" }] }]],
    "GET /backup-servers/1/certificate": [[200, { ...seen, trusted: true }]],
  });
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Confirm the new certificate" }));
  expect(await screen.findByText("Use the server's new certificate?")).toBeTruthy();
  expect(screen.queryByText("BB:11")).toBeNull();
  cleanup();

  serve({
    "GET /session": [[200, { ...signedIn, role: "operator" }]],
    "GET /backup-servers": [[200, { connections: [{ ...changed, address: "https://pbs.example.net:8007" }] }]],
  });
  render(<App />);
  expect(await screen.findByText("This server's certificate isn't the one you confirmed.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Confirm the new certificate" })).toBeNull();
});
