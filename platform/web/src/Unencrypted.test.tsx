import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { isUnencrypted, Unencrypted } from "./Unencrypted";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("knows when a connection can be read on the way", () => {
  expect(isUnencrypted({ protocol: "http:", hostname: "192.168.1.20" })).toBe(true);
  expect(isUnencrypted({ protocol: "http:", hostname: "ibramenu.lan" })).toBe(true);
  expect(isUnencrypted({ protocol: "https:", hostname: "192.168.1.20" })).toBe(false);
  expect(isUnencrypted({ protocol: "http:", hostname: "localhost" })).toBe(false);
  expect(isUnencrypted({ protocol: "http:", hostname: "127.0.0.1" })).toBe(false);
  expect(isUnencrypted({ protocol: "http:", hostname: "[::1]" })).toBe(false);
});

test("warns on plain HTTP, with a way out", () => {
  vi.stubGlobal("location", { protocol: "http:", hostname: "192.168.1.20" });
  render(<Unencrypted />);
  expect(screen.getByRole("note").textContent).toContain("This connection isn't encrypted.");
  expect(screen.getByRole("link", { name: "How to use HTTPS" }).getAttribute("href")).toContain("docs/https.md#https");
});

test("says nothing over HTTPS", () => {
  vi.stubGlobal("location", { protocol: "https:", hostname: "192.168.1.20" });
  render(<Unencrypted />);
  expect(screen.queryByRole("note")).toBeNull();
});
