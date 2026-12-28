import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const answer = (code: number, status: string) =>
  new Response(JSON.stringify({ status, version: "1.2.3" }), { status: code });

test("shows that the server and database work", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => answer(200, "ok")));
  render(<App />);
  expect(await screen.findByText("Ready")).toBeTruthy();
  expect(screen.getByText("1.2.3")).toBeTruthy();
});

test("shows a database problem", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => answer(503, "database unavailable")));
  render(<App />);
  expect(await screen.findByText("Not available")).toBeTruthy();
});

test("can try again when the server does not answer", async () => {
  const fetch = vi.fn(async (): Promise<Response> => {
    throw new TypeError("no connection");
  });
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  const button = await screen.findByRole("button", { name: "Try again" });

  fetch.mockImplementation(async () => answer(200, "ok"));
  fireEvent.click(button);
  expect(await screen.findByText("Ready")).toBeTruthy();
});
