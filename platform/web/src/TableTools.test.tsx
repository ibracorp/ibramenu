import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { matches, NoMatch, SortHeading, TableTools, useSort, useTableTools } from "./TableTools";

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

interface Row {
  name: string;
  size?: number;
}
const rows: Row[] = [{ name: "vm10", size: 3 }, { name: "Alpha" }, { name: "vm9", size: 20 }];

function Sorted({ name = "test" }: { name?: string }) {
  const sort = useSort<Row>(name, { Name: (row) => row.name, Size: (row) => row.size });
  return (
    <table>
      <thead>
        <tr>
          <SortHeading sort={sort} name="Name" />
          <SortHeading sort={sort} name="Size" />
          <SortHeading sort={sort} name="Notes" />
        </tr>
      </thead>
      <tbody>
        {sort.sorted(rows).map((row) => (
          <tr key={row.name}>
            <th scope="row">{row.name}</th>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
const order = () => screen.getAllByRole("rowheader").map((cell) => cell.textContent);

test("a heading sorts its table: lowest first, then highest first, then the page's own order", () => {
  render(<Sorted />);
  expect(order()).toEqual(["vm10", "Alpha", "vm9"]);
  // A column that can't be sorted has a plain heading.
  expect(screen.queryByRole("button", { name: "Notes" })).toBeNull();
  const name = screen.getByRole("button", { name: "Name" });
  fireEvent.click(name);
  // Numbers inside names count as numbers, and capitals don't matter.
  expect(order()).toEqual(["Alpha", "vm9", "vm10"]);
  expect(screen.getByRole("columnheader", { name: "Name" }).getAttribute("aria-sort")).toBe("ascending");
  fireEvent.click(name);
  expect(order()).toEqual(["vm10", "vm9", "Alpha"]);
  expect(screen.getByRole("columnheader", { name: "Name" }).getAttribute("aria-sort")).toBe("descending");
  fireEvent.click(name);
  expect(order()).toEqual(["vm10", "Alpha", "vm9"]);
  expect(screen.getByRole("columnheader", { name: "Name" }).getAttribute("aria-sort")).toBeNull();
});

test("a row without a value goes last either way, and the sorting is kept for the next visit", () => {
  const first = render(<Sorted />);
  const size = screen.getByRole("button", { name: "Size" });
  fireEvent.click(size);
  expect(order()).toEqual(["vm10", "vm9", "Alpha"]);
  fireEvent.click(size);
  expect(order()).toEqual(["vm9", "vm10", "Alpha"]);
  first.unmount();
  render(<Sorted />);
  expect(order()).toEqual(["vm9", "vm10", "Alpha"]);
  cleanup();
  // Another table has its own.
  render(<Sorted name="other" />);
  expect(order()).toEqual(["vm10", "Alpha", "vm9"]);
});

function Kept({ fresh = false }: { fresh?: boolean }) {
  const tools = useTableTools<"all" | "vm">("all", "kept", fresh);
  return (
    <TableTools
      label="Search"
      words={tools.words}
      onWords={tools.setWords}
      views={[
        { name: "all", label: "All" },
        { name: "vm", label: "VMs" },
      ]}
      view={tools.view}
      onView={tools.setView}
      shown={1}
      total={1}
    />
  );
}

test("the search words and the filter are kept between visits, until a link names one row", () => {
  const first = render(<Kept />);
  fireEvent.change(screen.getByRole("searchbox"), { target: { value: "plex" } });
  fireEvent.click(screen.getByRole("button", { name: "VMs" }));
  first.unmount();
  const second = render(<Kept />);
  expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("plex");
  expect(screen.getByRole("button", { name: "VMs" }).getAttribute("aria-pressed")).toBe("true");
  second.unmount();
  const third = render(<Kept fresh />);
  expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("");
  third.unmount();
  render(<Kept />);
  expect(screen.getByRole("button", { name: "All" }).getAttribute("aria-pressed")).toBe("true");
});

test("on a phone, where a table has no headings, the tools offer the sorting", () => {
  const choose = vi.fn();
  render(<TableTools label="Search" words="" onWords={() => {}} shown={1} total={1} sort={{ column: "Name", down: false, columns: ["Name", "Size"], choose }} />);
  fireEvent.change(screen.getByRole("combobox", { name: "Sort by" }), { target: { value: "Size" } });
  expect(choose).toHaveBeenCalledWith("Size");
  fireEvent.click(screen.getByRole("button", { name: "Reversed" }));
  expect(choose).toHaveBeenCalledWith("Name", true);
});
