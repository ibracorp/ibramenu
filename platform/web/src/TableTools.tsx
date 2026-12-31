import { useId, type ReactNode } from "react";
import { useRemembered } from "./remember";

/**
 * True if every word that was typed is found somewhere in the texts.
 * "plex run" finds a row that has "plex" in its name and "Running" as its state.
 */
export function matches(words: string, ...texts: (string | number | undefined | null)[]): boolean {
  const wanted = words.toLowerCase().split(/\s+/).filter(Boolean);
  if (wanted.length === 0) return true;
  const all = texts
    .filter((text) => text !== undefined && text !== null)
    .join("\n")
    .toLowerCase();
  return wanted.every((word) => all.includes(word));
}

/** A list that is this short is easy to read without a search box. */
export const fewRows = 5;

export interface View<Name extends string> {
  name: Name;
  label: string;
  /** How many rows the view holds. Shown after the label. */
  count?: number;
}

interface ToolsProps<Name extends string> {
  /** What the search box is for, such as "Search guests". Also its placeholder. */
  label: string;
  words: string;
  onWords: (words: string) => void;
  /** Buttons that choose a part of the list, such as virtual machines or containers. */
  views?: View<Name>[];
  view?: Name;
  onView?: (view: Name) => void;
  /** What the buttons choose between, for screen readers. */
  viewsLabel?: string;
  /** How many rows are shown, and how many there are. Said in words when they differ. */
  shown: number;
  total: number;
  /** How the table is sorted. On a phone, where a table has no headings to press, the tools offer it as a choice. */
  sort?: Pick<Sort<unknown>, "column" | "down" | "columns" | "choose">;
  /** More choices, such as a second group of buttons. */
  children?: ReactNode;
}

/** The search box and the filter buttons above a table. */
export function TableTools<Name extends string>({
  label,
  words,
  onWords,
  views,
  view,
  onView,
  viewsLabel = "Show",
  shown,
  total,
  sort,
  children,
}: ToolsProps<Name>) {
  const id = useId();
  return (
    <div className="row tools table-tools">
      {views && (
        <div className="views" role="group" aria-label={viewsLabel}>
          {views.map((one) => (
            <button key={one.name} type="button" aria-pressed={view === one.name} onClick={() => onView?.(one.name)}>
              {one.label}
              {one.count !== undefined && ` (${one.count})`}
            </button>
          ))}
        </div>
      )}
      {children}
      {sort && (
        <div className="sort-by">
          <select aria-label="Sort by" value={sort.column} onChange={(event) => sort.choose(event.target.value)}>
            <option value="">Sort by…</option>
            {sort.columns.map((column) => (
              <option key={column} value={column}>
                {column}
              </option>
            ))}
          </select>
          {sort.column && (
            <button type="button" className="quiet" aria-pressed={sort.down} onClick={() => sort.choose(sort.column, !sort.down)}>
              Reversed
            </button>
          )}
        </div>
      )}
      <div className="grow">
        <label className="hidden" htmlFor={id}>
          {label}
        </label>
        <input
          id={id}
          type="search"
          placeholder={label}
          value={words}
          onChange={(event) => onWords(event.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
      </div>
      <span className="muted count" aria-live="polite">
        {shown !== total && `Showing ${shown} of ${total}`}
      </span>
    </div>
  );
}

/**
 * Keeps what was typed and which view is chosen for one table. With a name, such as
 * "guests 1", both are still there when the person comes back from another page. With fresh,
 * the table starts unfiltered, for a link that names one of its rows.
 */
export function useTableTools<Name extends string>(first: Name, name?: string, fresh = false) {
  // A table without a name gets one that nothing else reads, so it starts fresh each time.
  const own = useId();
  const [words, setWords] = useRemembered<string>(name ? `words ${name}` : `unnamed ${own}`, "", fresh);
  const [view, setView] = useRemembered<string>(name ? `view ${name}` : `unnamed view ${own}`, first, fresh);
  return { words, setWords, view: view as Name, setView: setView as (view: Name) => void, filtered: words.trim() !== "" || view !== first };
}

/** What a row is sorted by in one column: a text, a number, or nothing, which always goes last. */
type SortValue = string | number | boolean | undefined | null;

/** The columns of a table that can be sorted, by heading, each with what it sorts a row by. */
export type SortColumns<Row> = Record<string, (row: Row) => SortValue>;

export interface Sort<Row> {
  /** The heading of the column the table is sorted by, or "" for the order the page gives it. */
  column: string;
  /** True when the highest comes first. */
  down: boolean;
  /** The headings that can be pressed. */
  columns: string[];
  /** What pressing a heading does: lowest first, then highest first, then the page's own order again. */
  press: (column: string) => void;
  choose: (column: string, down?: boolean) => void;
  sorted: (rows: Row[]) => Row[];
}

const empty = (value: SortValue) => value === undefined || value === null || value === "";

function compare(a: SortValue, b: SortValue): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  if (typeof a === "boolean" && typeof b === "boolean") return Number(a) - Number(b);
  // "vm9" comes before "vm10", and capitals don't matter.
  return String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: "base" });
}

/**
 * Sorts one table by the column whose heading was pressed, and remembers it under the table's
 * name like the search words. Rows that are equal keep the order the page gave them.
 */
export function useSort<Row>(name: string, by: SortColumns<Row>): Sort<Row> {
  // Kept as the heading, with a minus in front when the highest comes first.
  const [kept, setKept] = useRemembered<string>(`sort ${name}`, "");
  const down = kept.startsWith("-");
  const wanted = down ? kept.slice(1) : kept;
  const value = Object.hasOwn(by, wanted) ? by[wanted] : undefined;
  const column = value ? wanted : "";
  const choose = (next: string, reversed = false) => setKept(next && reversed ? `-${next}` : next);
  return {
    column,
    down: !!value && down,
    columns: Object.keys(by),
    press: (next) => (next !== column ? choose(next) : down ? choose("") : choose(next, true)),
    choose,
    sorted: (rows) => {
      if (!value) return rows;
      return [...rows].sort((first, second) => {
        const [a, b] = [value(first), value(second)];
        if (empty(a) || empty(b)) return Number(empty(a)) - Number(empty(b));
        return down ? compare(b, a) : compare(a, b);
      });
    },
  };
}

/**
 * The heading of a column. If the table can be sorted by it, the heading is a button, and an
 * arrow shows which way the table is sorted.
 */
export function SortHeading<Row>({ sort, name, children }: { sort: Sort<Row>; name: string; children?: ReactNode }) {
  if (!sort.columns.includes(name)) {
    return <th scope="col">{children ?? name}</th>;
  }
  const active = sort.column === name;
  return (
    <th scope="col" aria-sort={active ? (sort.down ? "descending" : "ascending") : undefined}>
      <button type="button" className="sort" title={`Sort by ${name.toLowerCase()}`} onClick={() => sort.press(name)}>
        {name}
      </button>
    </th>
  );
}

/** The line shown in place of a table when the search or the filter leaves nothing. */
export function NoMatch({ what, onClear }: { what: string; onClear: () => void }) {
  return (
    <p className="empty">
      No {what} match.{" "}
      <button type="button" className="quiet" onClick={onClear}>
        Clear the search
      </button>
    </p>
  );
}
