import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";

beforeEach(() => {
  window.history.replaceState(null, "", "/");
  window.localStorage.clear();
});

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

const nothing = { at: 1798430000, linux: [], proxmox: [] };
const steps = (...done: string[]) =>
  ["server", "two-factor", "schedule", "alerts", "backup"].map((id) => ({ id, done: done.includes(id) }));

/** Lets the server answer by address. What a page asks for that isn't listed gets an empty answer. */
function server(session: object, tourSteps: object[] = []) {
  const fetch = vi.fn(async (path: string, options?: RequestInit) => {
    const method = options?.method ?? "GET";
    let body: object = {};
    if (path === "/api/v1/session") body = session;
    else if (path === "/api/v1/overview") body = nothing;
    else if (path === "/api/v1/tour") {
      body = { state: method === "PUT" ? JSON.parse(String(options?.body)).state : "new", steps: tourSteps };
    } else if (path === "/api/v1/proxmox") body = { connections: [] };
    else if (path === "/api/v1/hosts") body = { hosts: [] };
    return new Response(JSON.stringify(body), { status: 200 });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const saved = (fetch: ReturnType<typeof server>) =>
  fetch.mock.calls.filter(([path, options]) => path === "/api/v1/tour" && options?.method === "PUT").map(([, options]) => JSON.parse(String(options?.body)));
const asked = (fetch: ReturnType<typeof server>, path: string) => fetch.mock.calls.filter(([to]) => to === path).length;
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
// The entries of the menu and the tabs under it that the tour points at. On a phone, "More" stands for what is behind it.
const marked = () => [...document.querySelectorAll("nav a.pointed")].map((link) => link.textContent);
const moreMarked = () => document.querySelector("nav .more-button")?.classList.contains("pointed") ?? false;
const ada = { state: "signed-in", name: "Ada", version: "1.2.3", role: "admin" };

test("a new administrator is shown around and then helped to connect a first server", async () => {
  const fetch = server({ ...ada, tour: "new" }, steps());
  render(<App />);
  const tour = await screen.findByRole("dialog", { name: "Welcome to IBRAMENU, Ada" });
  expect(within(tour).getByText("Tour, 1 of 7")).toBeTruthy();
  // The page behind it stays in use.
  expect(await screen.findByText("Welcome to IBRAMENU.")).toBeTruthy();
  expect(marked()).toEqual([]);

  press("Start the tour");
  expect(screen.getByRole("dialog", { name: "Home" })).toBeTruthy();
  expect(marked()).toEqual(["Home"]);
  press("Next");
  expect(screen.getByRole("dialog", { name: "Proxmox" })).toBeTruthy();
  expect(marked()).toEqual(["Proxmox", "Servers", "Create", "Backup Server"]);
  expect(moreMarked()).toBe(false);
  expect(window.location.pathname).toBe("/proxmox");
  expect(await screen.findByRole("heading", { name: "Proxmox servers" })).toBeTruthy();
  press("Back");
  expect(window.location.pathname).toBe("/");
  press("Next");
  for (const [title, page] of [
    ["Linux servers", "/linux"],
    ["Apps", "/apps"],
    ["Maintenance and Alerts", "/maintenance"],
    ["Activity and Settings", "/activity"],
  ]) {
    press("Next");
    expect(screen.getByRole("dialog", { name: title })).toBeTruthy();
    expect(window.location.pathname).toBe(page);
  }
  expect(document.activeElement?.textContent).toBe("Activity and Settings");

  press("Next");
  const end = screen.getByRole("dialog", { name: "Connect your first server" });
  expect(end.textContent).toContain("paste the command into your node's shell as root");
  expect(marked()).toEqual([]);
  expect(saved(fetch)).toEqual([]);
  press("Connect a Proxmox server");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(window.location.pathname).toBe("/proxmox");
  // From now on the home page lists what is left.
  expect(saved(fetch)).toEqual([{ state: "guide" }]);
});

test("the tour can be skipped, with a button or with Escape", async () => {
  const fetch = server({ ...ada, tour: "new" }, steps("server"));
  render(<App />);
  await screen.findByRole("dialog");
  // The tour starts listening for keys and clicks just after it is drawn. A test is faster than a person.
  await act(async () => {});
  press("Skip the tour");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(saved(fetch)).toEqual([{ state: "guide" }]);
  cleanup();

  const again = server({ ...ada, tour: "new" }, steps("server"));
  render(<App />);
  await screen.findByRole("dialog");
  // The tour starts listening for keys and clicks just after it is drawn. A test is faster than a person.
  await act(async () => {});
  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(saved(again)).toEqual([{ state: "guide" }]);
});

test("someone with servers already connected isn't asked to connect one", async () => {
  server({ ...ada, tour: "new" }, steps("server"));
  render(<App />);
  await screen.findByRole("dialog");
  for (let stop = 0; stop < 7; stop++) press(stop === 0 ? "Start the tour" : "Next");
  const end = await screen.findByRole("dialog", { name: "That's the tour" });
  expect(end.textContent).toContain("Home keeps a short list");
  expect(screen.queryByRole("button", { name: "Connect a Proxmox server" })).toBeNull();
});

test("a viewer gets the tour without the parts only an administrator can do", async () => {
  const fetch = server({ state: "signed-in", name: "Vik", version: "1.2.3", role: "viewer", tour: "new" });
  render(<App />);
  await screen.findByRole("dialog", { name: "Welcome to IBRAMENU, Vik" });
  press("Start the tour");
  press("Next");
  expect(marked()).toEqual(["Proxmox", "Servers", "Backup Server"]);
  expect(screen.getByRole("dialog").textContent).not.toContain("Create builds");
  for (let stop = 0; stop < 5; stop++) press("Next");
  const end = screen.getByRole("dialog", { name: "That's the tour" });
  expect(end.textContent).toContain("Your role is viewer");
  expect(end.textContent).toContain("An administrator connects servers and manages people.");
  expect(screen.queryByRole("button", { name: "Connect a Proxmox server" })).toBeNull();
  press("Done");
  expect(screen.queryByRole("dialog")).toBeNull();
  // A viewer has nothing to set up, so nothing is listed afterwards either.
  expect(saved(fetch)).toEqual([{ state: "done" }]);
  expect(asked(fetch, "/api/v1/tour")).toBe(1);
  expect(window.location.pathname).toBe("/");
});

test("nobody who is done with the tour is interrupted, and nothing is asked of the server for it", async () => {
  const fetch = server(ada);
  render(<App />);
  expect(await screen.findByText("Welcome to IBRAMENU.")).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("heading", { name: "Getting started" })).toBeNull();
  expect(asked(fetch, "/api/v1/tour")).toBe(0);
});

test("the home page lists what is left to set up until it is hidden", async () => {
  const fetch = server({ ...ada, tour: "guide" }, steps("server", "alerts"));
  render(<App />);
  const list = (await screen.findByRole("heading", { name: "Getting started" })).closest("section")!;
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(within(list).getByText("2 of 5 done")).toBeTruthy();
  const lines = within(list).getAllByRole("listitem").map((line) => line.textContent);
  expect(lines[0]).toBe("Connect your first server (done)");
  expect(lines[1]).toBe("Turn on two-factor codes (to do) Protect your sign-in with a code from an authenticator app. Open Account");
  expect(lines[3]).toBe("Set up alerts (done)");
  expect(within(list).getByRole("link", { name: "Open Backup" }).getAttribute("href")).toBe("/backup");

  press("Hide this list");
  expect(screen.queryByRole("heading", { name: "Getting started" })).toBeNull();
  expect(saved(fetch)).toEqual([{ state: "done" }]);
});

test("the list on a new install offers both kinds of server", async () => {
  server({ ...ada, tour: "guide" }, steps());
  render(<App />);
  const list = (await screen.findByRole("heading", { name: "Getting started" })).closest("section")!;
  expect(within(list).getByRole("link", { name: "Connect a Proxmox server" }).getAttribute("href")).toBe("/proxmox");
  expect(within(list).getByRole("link", { name: "add a Linux server" }).getAttribute("href")).toBe("/linux");
});

test("the tour can be taken again from the Account page", async () => {
  const fetch = server(ada, steps("server"));
  window.history.replaceState(null, "", "/account");
  render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Take the tour" }));
  expect(await screen.findByRole("dialog", { name: "Welcome to IBRAMENU, Ada" })).toBeTruthy();
  expect(window.location.pathname).toBe("/");
  expect(saved(fetch)).toEqual([{ state: "new" }]);
});

test("in a demo each browser remembers the tour for itself, because everyone shares the account", async () => {
  const demo = { name: "demo", password: "ibramenu-demo" };
  const fetch = server({ ...ada, name: "demo", tour: "new", demo });
  render(<App />);
  const tour = await screen.findByRole("dialog", { name: "Welcome to IBRAMENU, demo" });
  expect(tour.textContent).toContain("The servers in this demo are made up");
  press("Skip the tour");
  expect(saved(fetch)).toEqual([]);
  expect(asked(fetch, "/api/v1/tour")).toBe(0);
  cleanup();

  render(<App />);
  await waitFor(() => expect(asked(fetch, "/api/v1/overview")).toBe(2));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("heading", { name: "Getting started" })).toBeNull();
});
