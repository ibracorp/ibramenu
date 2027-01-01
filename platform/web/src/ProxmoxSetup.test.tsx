import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi, beforeEach } from "vitest";
import { App } from "./App";

// The home page is at "/". These tests are about the Proxmox page, unless one goes elsewhere.
beforeEach(() => window.history.replaceState(null, "", "/proxmox"));

afterEach(() => {
  cleanup();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
});

/** Lets the server answer by route, and remembers what was sent. */
function serverRoutes(routes: Record<string, () => [number, object]>) {
  const requests: { route: string; body?: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      const route = `${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`;
      requests.push({ route, body: options?.body ? JSON.parse(String(options.body)) : undefined });
      const [code, body] = routes[route]?.() ?? [404, { error: `no answer for ${route}` }];
      return new Response(JSON.stringify(body), { status: code });
    }),
  );
  return requests;
}

const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const signedIn = { state: "signed-in", name: "Ada", version: "1.2.3" };
const inventory = { nodes: [], guests: [], storage: [], backupJobs: [], attention: [] };
const command = "bash <<'IBRAMENU_SETUP'\n# IBRAMENU setup\nIBRAMENU_SETUP\n";

test("connects a Proxmox server with one command and its setup code", async () => {
  const connection = { id: 1, address: "https://pve.example.net:8006", tokenId: "ibramenu@pve!setup", version: "9.3.1" };
  let connections: object[] = [];
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections }],
    "GET /proxmox/1/inventory": () => [200, inventory],
    "POST /proxmox/setup-command": () => [200, { command }],
    "POST /proxmox": () => {
      connections = [connection];
      return [
        200,
        {
          state: "connected",
          connection,
          levels: [{ level: "control", problem: "Proxmox refused the token. Check the token ID and the secret." }],
        },
      ];
    },
  });
  // The page is opened over plain HTTP, where only the older way of copying works.
  const copy = vi.fn(() => true);
  Object.defineProperty(document, "execCommand", { value: copy, configurable: true });
  vi.stubGlobal("isSecureContext", false);

  render(<App />);
  await screen.findByText("No Proxmox servers connected yet.");
  // Seeing the server is always part of a new connection.
  expect((screen.getByLabelText(/See everything/) as HTMLInputElement).disabled).toBe(true);
  fireEvent.click(screen.getByLabelText(/Control guests/));
  type("Only these guests", "101, 105");
  press("Show the command");
  expect((await screen.findByTestId("setup-command-new")).textContent).toBe(command);
  expect(requests.at(-1)?.body).toEqual({ look: true, control: true, create: false, guests: [101, 105] });

  press("Copy the command");
  expect(await screen.findByRole("button", { name: "Copied" })).toBeTruthy();
  expect(copy).toHaveBeenCalledWith("copy");

  // Another choice takes the old command away, so that it cannot be run by mistake.
  // Downloading templates can only be chosen together with creating.
  expect(screen.queryByLabelText(/Download container templates/)).toBeNull();
  fireEvent.click(screen.getByLabelText(/Create guests/));
  expect(screen.queryByTestId("setup-command-new")).toBeNull();
  fireEvent.click(screen.getByLabelText(/Download container templates/));
  press("Show the command");
  await screen.findByTestId("setup-command-new");
  expect(requests.at(-1)?.body).toEqual({ look: true, control: true, create: true, templates: true, guests: [101, 105] });
  fireEvent.click(screen.getByLabelText(/Download container templates/));
  expect(screen.queryByTestId("setup-command-new")).toBeNull();

  type("Address", "pve.example.net");
  type("Setup code", "ibramenu-pve-abc");
  press("Connect");
  expect(await screen.findByText("Connected, Proxmox VE 9.3.1")).toBeTruthy();
  expect(requests.find((request) => request.route === "POST /proxmox")?.body).toEqual({
    address: "pve.example.net",
    code: "ibramenu-pve-abc",
  });
  // The server is connected, and the page says which part did not work.
  expect(screen.getByText("Controlling guests: Proxmox refused the token. Check the token ID and the secret.")).toBeTruthy();
  Reflect.deleteProperty(document, "execCommand");
});

test("refuses guests that are not numbers before asking for a command", async () => {
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [] }],
  });
  render(<App />);
  await screen.findByText("No Proxmox servers connected yet.");
  fireEvent.click(screen.getByLabelText(/Control guests/));
  type("Only these guests", "media, 105");
  press("Show the command");
  expect(await screen.findByText("List the guests by their numbers, such as 101, 105.")).toBeTruthy();
  expect(requests.some((request) => request.route.startsWith("POST"))).toBe(false);
});

test("adds creating to a connected server with a new setup code", async () => {
  const connection = {
    id: 3,
    address: "https://pve.example.net:8006",
    tokenId: "ibramenu@pve!ibramenu",
    actionTokenId: "ibramenu-actions@pve!actions",
    version: "8.4.1",
  };
  let createTokenId: string | undefined;
  const requests = serverRoutes({
    "GET /session": () => [200, signedIn],
    "GET /proxmox": () => [200, { connections: [{ ...connection, createTokenId }] }],
    "GET /proxmox/3/inventory": () => [200, inventory],
    "GET /proxmox/3/jobs": () => [200, { jobs: [] }],
    "POST /proxmox/setup-command": () => [200, { command }],
    "PUT /proxmox/3/setup-code": () => {
      createTokenId = "ibramenu-create@pve!setup";
      return [200, { connection: { ...connection, createTokenId }, levels: [{ level: "create", tokenId: createTokenId }] }];
    },
  });
  render(<App />);
  expect(await screen.findByText("Creating guests is off.")).toBeTruthy();
  press("Change permissions for pve.example.net:8006");
  const card = within(screen.getByText("Creating guests is off.").closest("li")!);
  // What is already on is not ticked, so the accounts made by hand are left alone.
  expect((card.getByLabelText(/Control guests/) as HTMLInputElement).checked).toBe(false);
  expect((card.getByLabelText(/Create guests/) as HTMLInputElement).checked).toBe(true);
  fireEvent.click(card.getByRole("button", { name: "Show the command" }));
  await screen.findByTestId("setup-command-3");
  expect(requests.at(-1)?.body).toEqual({ look: false, control: false, create: true });

  fireEvent.change(card.getByLabelText("Setup code"), { target: { value: "ibramenu-pve-xyz" } });
  fireEvent.click(card.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Creating guests is on, with token ibramenu-create@pve!setup.")).toBeTruthy();
  expect(requests.find((request) => request.route === "PUT /proxmox/3/setup-code")?.body).toEqual({ code: "ibramenu-pve-xyz" });
  expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
});
