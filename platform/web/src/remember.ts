import { useCallback, useState } from "react";

/**
 * What a person typed or chose above a list is kept while they look at other
 * pages: the search words, the chosen filter and how a table is sorted. It is
 * kept in the browser's tab only (sessionStorage), so it is still there after
 * a reload, gone when the tab closes, and never sent to the server.
 *
 * Each list has a name of its own, such as "guests 1" for the guests of the
 * Proxmox server with the number 1.
 */
const prefix = "ibramenu kept ";

function read<T>(name: string, first: T): T {
  try {
    const kept = window.sessionStorage.getItem(prefix + name);
    if (kept === null) return first;
    const value: unknown = JSON.parse(kept);
    // What was kept by an older version may be of another kind. Then the list starts fresh.
    return typeof value === typeof first ? (value as T) : first;
  } catch {
    return first; // a browser that keeps nothing still works
  }
}

/** Keeps a value for a list, for the page that shows it next. The quick search uses it to hand its words on. */
export function remember<T>(name: string, value: T, first?: T) {
  try {
    if (value === first) window.sessionStorage.removeItem(prefix + name);
    else window.sessionStorage.setItem(prefix + name, JSON.stringify(value));
  } catch {
    // Without storage, the choice lasts as long as the page is shown.
  }
}

/**
 * Like useState, but the value comes back when the person returns to the page. With fresh, what
 * was kept is dropped first: a link that names one row must not find that row filtered away.
 */
export function useRemembered<T extends string | number | boolean>(name: string, first: T, fresh = false): [T, (next: T) => void] {
  const [value, setValue] = useState<T>(() => {
    if (!fresh) return read(name, first);
    remember(name, first, first);
    return first;
  });
  const set = useCallback(
    (next: T) => {
      setValue(next);
      remember(name, next, first);
    },
    [name, first],
  );
  return [value, set];
}

/** Forgets everything that was kept, when the person signs out. */
export function forgetAll() {
  try {
    const store = window.sessionStorage;
    const names = Array.from({ length: store.length }, (_, index) => store.key(index)).filter((key) => key?.startsWith(prefix));
    for (const name of names) if (name) store.removeItem(name);
  } catch {
    // Nothing was kept.
  }
}
