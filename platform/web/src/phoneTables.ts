import { useEffect } from "react";

/**
 * On a phone a table has no room for its columns, so style.css shows each row
 * as a small card: the row's name on top, then one line for each cell, with
 * the column's heading in front of it. The heading comes from here: every
 * cell gets a data-label attribute with the words of its column.
 *
 * This is done for all tables at once, and again whenever a page changes, so
 * that a new table gets it without anyone having to think of it.
 */
export function labelTable(table: HTMLTableElement) {
  const headings = Array.from(table.querySelectorAll<HTMLTableCellElement>(":scope > thead > tr:last-child > th"));
  if (headings.length === 0) return;
  const labels = headings.map((heading) => heading.textContent?.trim() ?? "");
  for (const row of table.querySelectorAll<HTMLTableRowElement>(":scope > tbody > tr")) {
    let column = 0;
    for (const cell of Array.from(row.cells)) {
      const label = labels[column] ?? "";
      // A cell across several columns belongs to none of them.
      if (cell.tagName === "TD" && label && cell.colSpan === 1 && cell.getAttribute("data-label") !== label) {
        cell.setAttribute("data-label", label);
      }
      column += cell.colSpan || 1;
    }
  }
}

/** Labels the cells of every table on the page, now and whenever the page changes. */
export function useLabelledTables() {
  useEffect(() => {
    const all = () => document.querySelectorAll("table").forEach(labelTable);
    all();
    if (typeof MutationObserver === "undefined") return;
    let waiting = false;
    const watcher = new MutationObserver(() => {
      if (waiting) return;
      waiting = true;
      // Many changes arrive together when a page is drawn; one look afterwards covers them all.
      queueMicrotask(() => {
        waiting = false;
        all();
      });
    });
    // Only added and removed elements matter. The labels written here are attributes, which are not watched.
    watcher.observe(document.body, { childList: true, subtree: true, characterData: true });
    return () => watcher.disconnect();
  }, []);
}
