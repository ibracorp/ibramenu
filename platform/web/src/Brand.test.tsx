import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Footer } from "./Brand";

afterEach(cleanup);

test("the foot of the page says which version runs, and what kind it is", () => {
  const { rerender } = render(<Footer version="3.0.0-preview.2" />);
  expect(screen.getByText(/IBRAMENU 3\.0\.0-preview\.2, an early preview/)).toBeTruthy();
  rerender(<Footer version="3.0.0-dev" />);
  expect(screen.getByText(/IBRAMENU 3\.0\.0-dev, built from the code in development/)).toBeTruthy();
  rerender(<Footer version="3.0.0" />);
  expect(screen.getByText("IBRAMENU 3.0.0")).toBeTruthy();
  rerender(<Footer />);
  expect(screen.queryByText(/IBRAMENU 3/)).toBeNull();
});

test("the foot of the page links to the licence, the licences of the parts and the rules for the name", () => {
  render(<Footer />);
  expect(screen.getByRole("link", { name: "GPL, version 3 or later" }).getAttribute("href")).toBe("/license.txt");
  expect(screen.getByRole("link", { name: "Built with" }).getAttribute("href")).toBe("/third-party-licenses.txt");
  expect(screen.getByRole("link", { name: "Names and logos" }).getAttribute("href")).toMatch(/TRADEMARKS\.md$/);
});
