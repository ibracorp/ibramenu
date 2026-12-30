import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { PageError } from "./PageError";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function Broken(): never {
  throw new Error("cannot read the list");
}

test("stands in for a page that broke, and leaves the rest alone", () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(
    <>
      <nav>Menu</nav>
      <PageError>
        <Broken />
      </PageError>
    </>,
  );
  expect(screen.getByText("Menu")).toBeTruthy();
  expect(screen.getByRole("heading", { name: "Something went wrong" })).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toContain("unexpected error");
  expect(screen.getByText("cannot read the list")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Reload" })).toBeTruthy();
});

test("shows the page when nothing is wrong", () => {
  render(
    <PageError>
      <p>All good</p>
    </PageError>,
  );
  expect(screen.getByText("All good")).toBeTruthy();
});
