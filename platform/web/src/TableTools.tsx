import { useId, useState, type ReactNode } from "react";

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

/** Keeps what was typed and which view is chosen for one table. */
export function useTableTools<Name extends string>(first: Name) {
  const [words, setWords] = useState("");
  const [view, setView] = useState<Name>(first);
  return { words, setWords, view, setView, filtered: words.trim() !== "" || view !== first };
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
