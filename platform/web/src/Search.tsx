import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import { arrive } from "./address";
import { Icon } from "./Brand";
import { remember } from "./remember";
import { useCan } from "./Role";
import { fixedEntries, groupWords, readEntries, results, type Found, type PageEntry } from "./searchIndex";

/** How long what was read stays good, in milliseconds. Opening the search again within it asks nothing. */
const freshFor = 30_000;

/** What the last search read, so that opening it again shows results at once. */
let kept: { at: number; role: string; entries: Found[] } | undefined;

/** Forgets what was read, when the person signs out. */
export function forgetSearch() {
  kept = undefined;
}

/** True on a Mac, an iPhone or an iPad, where the key is Command and not Ctrl. */
const apple = () => /Mac|iPhone|iPad/.test(window.navigator.platform ?? "");

/** The keys that open the search, as the button shows them. */
export const searchKeys = () => (apple() ? "⌘K" : "Ctrl K");

interface SearchProps {
  /** The pages of the menu that this person can open. */
  pages: PageEntry[];
  onClose: () => void;
  onSignOut: () => void;
}

/**
 * The quick search: one box that finds every guest, server, container, app and page, and
 * starts what people commonly do. It opens with Ctrl+K, with "/" or from the button in the
 * bar. Choosing a result never changes a server: at most it opens the page's own question.
 */
export function Search({ pages, onClose, onSignOut }: SearchProps) {
  const { role } = useCan();
  const [typed, setTyped] = useState("");
  const [read, setRead] = useState<Found[]>(() => (kept?.role === role ? kept.entries : []));
  const [reading, setReading] = useState(false);
  const [missed, setMissed] = useState<string[]>([]);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const id = useId();

  // What was focused before goes back into focus when the search closes without a choice.
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    input.current?.focus();
    return () => {
      if (document.activeElement === document.body || !document.activeElement) before?.focus?.({ preventScroll: true });
    };
  }, []);

  // Everything is read when the search opens, unless it was read a moment ago.
  useEffect(() => {
    if (kept && kept.role === role && Date.now() - kept.at < freshFor) return;
    const found: Found[] = [];
    let shown = true;
    setReading(true);
    const reading = readEntries(
      role,
      (more) => {
        found.push(...more);
        // Until everything has answered, what the last search read stays beside the new.
        if (shown) setRead((before) => [...before.filter((old) => !found.some((entry) => entry.key === old.key)), ...found]);
      },
      (what) => shown && setMissed((before) => (before.includes(what) ? before : [...before, what])),
    );
    void reading.done.then(() => {
      kept = { at: Date.now(), role, entries: found };
      if (!shown) return;
      setRead(found);
      setReading(false);
    });
    return () => {
      // The requests go on after the search closes, so that the next opening is quick.
      shown = false;
    };
  }, [role]);

  const fixed = useMemo(() => fixedEntries(pages, role), [pages, role]);
  const groups = useMemo(() => results([...fixed, ...read], typed), [fixed, read, typed]);
  const flat = groups.flatMap((group) => group.entries);
  const chosen = flat[Math.min(active, flat.length - 1)];

  // The marked result stays in view while the arrows move through a long list.
  useEffect(() => {
    list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView?.({ block: "nearest" });
  }, [chosen?.key]);

  function choose(entry: Found) {
    onClose();
    if (entry.signOut) return onSignOut();
    if (entry.outside) return void window.open(entry.outside, "_blank", "noopener,noreferrer");
    for (const [name, value] of entry.hand ?? []) remember(name, value);
    if (entry.to) arrive(entry.to);
  }

  function key(event: KeyboardEvent) {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (flat.length === 0) return;
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive((Math.min(active, flat.length - 1) + step + flat.length) % flat.length);
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (chosen) choose(chosen);
    } else if (event.key === "Escape") {
      // Only the search closes, not the tour or a menu behind it.
      event.preventDefault();
      event.stopPropagation();
      onClose();
    } else if (event.key === "Tab") {
      // The keyboard stays in the search while it is open.
      event.preventDefault();
    }
  }

  function click(event: MouseEvent, entry: Found) {
    // Ctrl or a middle click opens a result in a new tab, like any link.
    if (entry.to && !entry.hand && (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0)) return;
    event.preventDefault();
    choose(entry);
  }

  const optionId = (entry: Found) => `${id}-${flat.indexOf(entry)}`;
  const words = typed.trim();

  return (
    <div className="search-back" onMouseDown={(event) => event.target === event.currentTarget && onClose()}>
      <div className="search" role="dialog" aria-modal="true" aria-label="Search" onKeyDown={key}>
        <div className="search-box">
          <Icon name="search" />
          <input
            ref={input}
            type="text"
            role="combobox"
            aria-label="Search everything"
            aria-expanded="true"
            aria-controls={`${id}-list`}
            aria-autocomplete="list"
            aria-activedescendant={chosen ? optionId(chosen) : undefined}
            placeholder="Search servers, guests, containers, apps and pages"
            value={typed}
            onChange={(event) => {
              setTyped(event.target.value);
              setActive(0);
            }}
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            enterKeyHint="go"
          />
          <button type="button" className="quiet" onClick={onClose}>
            Close
          </button>
        </div>
        <div className="search-results" role="listbox" id={`${id}-list`} aria-label="Results" ref={list}>
          {groups.map(({ group, entries }) => (
            <div key={group} role="group" aria-labelledby={`${id}-${group}`}>
              <div className="search-group" id={`${id}-${group}`}>
                {groupWords[group]}
              </div>
              {entries.map((entry) => (
                <a
                  key={entry.key}
                  id={optionId(entry)}
                  role="option"
                  aria-selected={entry === chosen}
                  href={entry.outside ?? entry.to ?? "/"}
                  tabIndex={-1}
                  onClick={(event) => click(event, entry)}
                  onMouseMove={() => entry !== chosen && setActive(flat.indexOf(entry))}
                >
                  <span className="search-title">{entry.title}</span>
                  {entry.detail && <span className="search-detail">{entry.detail}</span>}
                  {entry.state && <span className={`note${entry.tone ? ` ${entry.tone}` : ""}`}>{entry.state}</span>}
                </a>
              ))}
            </div>
          ))}
          {flat.length === 0 && !reading && <p className="empty">Nothing matches "{words}".</p>}
        </div>
        {reading && <p role="status" className="working">Looking through your servers…</p>}
        {!reading && missed.length > 0 && (
          <p className="bad search-note">Couldn't read {missed.join(", ")}, so some results may be missing.</p>
        )}
        <p className="muted search-keys" aria-hidden="true">
          <kbd>↑</kbd> <kbd>↓</kbd> to move, <kbd>Enter</kbd> to open, <kbd>Esc</kbd> to close
        </p>
      </div>
    </div>
  );
}
