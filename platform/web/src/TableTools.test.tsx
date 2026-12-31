import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { matches, NoMatch, TableTools } from "./TableTools";

afterEach(cleanup);

test("every typed word must be found, in any of the texts, whatever the case", () => {
  expect(matches("", "plex")).toBe(true);
  expect(matches("  ", "plex")).toBe(true);
  expect(matches("PLEX", "plex-server", 105)).toBe(true);
  expect(matches("plex 105", "plex-server", 105)).toBe(true);
  expect(matches("plex run", "plex-server", "Running")).toBe(true);
  expect(matches("plex stopped", "plex-server", "Running")).toBe(false);
  expect(matches("x", undefined, null)).toBe(false);
});

test("the tools show a search box, the views with their counts, and how many rows are left", () => {
  const onWords = vi.fn();
  const onView = vi.fn();
  render(
    <TableTools
      label="Search guests"
      words=""
      onWords={onWords}
      views={[
        { name: "all", label: "All", count: 5 },
        { name: "vm", label: "VMs", count: 2 },
      ]}
      view="all"
      onView={onView}
      shown={2}
      total={5}
    />,
  );
  expect(screen.getByRole("button", { name: "All (5)" }).getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(screen.getByRole("button", { name: "VMs (2)" }));
  expect(onView).toHaveBeenCalledWith("vm");
  fireEvent.change(screen.getByRole("searchbox", { name: "Search guests" }), { target: { value: "plex" } });
  expect(onWords).toHaveBeenCalledWith("plex");
  expect(screen.getByText("Showing 2 of 5")).toBeTruthy();
});

test("nothing is said about the count while every row is shown", () => {
  render(<TableTools label="Search" words="" onWords={() => {}} shown={5} total={5} />);
  expect(screen.queryByText(/Showing/)).toBeNull();
});

test("the line for no matches offers to clear the search", () => {
  const onClear = vi.fn();
  render(<NoMatch what="containers" onClear={onClear} />);
  expect(screen.getByText(/No containers match/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Clear the search" }));
  expect(onClear).toHaveBeenCalled();
});
