import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test } from "vitest";
import page from "../index.html?raw";
import early from "../public/theme.js?raw";
import { ThemeSwitch } from "./ThemeSwitch";

const root = document.documentElement;

function barColours() {
  return Array.from(document.querySelectorAll('meta[name="theme-color"]'), (colour) => colour.getAttribute("content"));
}

beforeEach(() => {
  window.localStorage.clear();
  delete root.dataset.theme;
  // The two lines of index.html that colour a phone's bar above the page.
  document.head.innerHTML =
    '<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)" />' +
    '<meta name="theme-color" content="#19121b" media="(prefers-color-scheme: dark)" />';
});
afterEach(cleanup);

async function choose(name: string) {
  fireEvent.click(screen.getByRole("button", { name: "Appearance" }));
  await act(async () => {});
  fireEvent.click(screen.getByRole("menuitemradio", { name }));
}

test("IBRAMENU follows the device until a person chooses", () => {
  render(<ThemeSwitch />);
  expect(root.dataset.theme).toBeUndefined();
  expect(barColours()).toEqual(["#ffffff", "#19121b"]);
  fireEvent.click(screen.getByRole("button", { name: "Appearance" }));
  expect(screen.getByRole("menuitemradio", { name: "Match my device" }).getAttribute("aria-checked")).toBe("true");
  expect(screen.getByRole("menuitemradio", { name: "Dark" }).getAttribute("aria-checked")).toBe("false");
});

test("choosing dark shows it at once and keeps it for this browser", async () => {
  render(<ThemeSwitch />);
  await choose("Dark");
  expect(root.dataset.theme).toBe("dark");
  expect(window.localStorage.getItem("ibramenu theme")).toBe("dark");
  // The bar of a phone or an installed app is dark as well, whatever the device says.
  expect(barColours()).toEqual(["#19121b", "#19121b"]);

  cleanup();
  delete root.dataset.theme;
  render(<ThemeSwitch />);
  expect(root.dataset.theme).toBe("dark");
  fireEvent.click(screen.getByRole("button", { name: "Appearance" }));
  expect(screen.getByRole("menuitemradio", { name: "Dark" }).getAttribute("aria-checked")).toBe("true");
});

test("Match my device forgets the choice", async () => {
  window.localStorage.setItem("ibramenu theme", "light");
  render(<ThemeSwitch />);
  expect(root.dataset.theme).toBe("light");
  expect(barColours()).toEqual(["#ffffff", "#ffffff"]);
  await choose("Match my device");
  expect(root.dataset.theme).toBeUndefined();
  expect(window.localStorage.getItem("ibramenu theme")).toBeNull();
  expect(barColours()).toEqual(["#ffffff", "#19121b"]);
});

test("something else that was kept is not a theme", () => {
  window.localStorage.setItem("ibramenu theme", "purple");
  render(<ThemeSwitch />);
  expect(root.dataset.theme).toBeUndefined();
});

// The file that runs before the page is drawn must read the same choice, and the page must load it.
test("the choice is applied before the page is drawn", () => {
  expect(page).toContain('<script src="/theme.js"></script>');
  expect(page.indexOf("/theme.js")).toBeLessThan(page.indexOf("/src/main.tsx"));

  window.localStorage.setItem("ibramenu theme", "dark");
  new Function(early)();
  expect(root.dataset.theme).toBe("dark");

  delete root.dataset.theme;
  window.localStorage.setItem("ibramenu theme", "purple");
  new Function(early)();
  expect(root.dataset.theme).toBeUndefined();
});
