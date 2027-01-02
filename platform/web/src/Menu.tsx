import { useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";

interface MenuProps {
  /** What the button says, or its icon. */
  label: ReactNode;
  /** The button's name for a screen reader, if the label alone doesn't say enough. */
  name?: string;
  /** What the list of choices is, for a screen reader. */
  listLabel: string;
  choices: [label: string, choose: () => void][];
  /** For a list where one choice is in force, such as light or dark: the label of that one. */
  current?: string;
  /** A lesser button, without a frame. */
  quiet?: boolean;
  /** True while nothing can be chosen. */
  disabled?: boolean;
}

/**
 * One button that opens a short list of choices under it.
 *
 * The keyboard works as in any menu: the list takes the focus when it opens, the arrow keys, Home
 * and End move through it, and Escape or a choice gives the focus back to the button.
 */
export function Menu({ label, name, listLabel, choices, current, quiet, disabled }: MenuProps) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLUListElement>(null);
  // The arrow up key opens the list at its end.
  const startAtEnd = useRef(false);

  const items = () => [...(list.current?.querySelectorAll<HTMLButtonElement>("button") ?? [])];

  // The list takes the focus when it opens: at the choice in force, or else at the first one.
  useEffect(() => {
    if (!open) return;
    const all = items();
    const checked = all.find((item) => item.getAttribute("aria-checked") === "true");
    (startAtEnd.current ? all.at(-1) : (checked ?? all[0]))?.focus();
    startAtEnd.current = false;
  }, [open]);

  /** Closes the list and puts the focus back on its button, unless the person is already elsewhere. */
  function close() {
    const active = document.activeElement;
    if (!active || active === document.body || box.current?.contains(active)) button.current?.focus();
    setOpen(false);
  }

  function buttonKeys(event: ReactKeyboardEvent) {
    if (disabled || (event.key !== "ArrowDown" && event.key !== "ArrowUp")) return;
    event.preventDefault();
    startAtEnd.current = event.key === "ArrowUp";
    setOpen(true);
  }

  function listKeys(event: ReactKeyboardEvent) {
    const all = items();
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    let next: HTMLButtonElement | undefined;
    if (event.key === "ArrowDown") next = all[(at + 1) % all.length];
    else if (event.key === "ArrowUp") next = all[(at - 1 + all.length) % all.length];
    else if (event.key === "Home") next = all[0];
    else if (event.key === "End") next = all.at(-1);
    else if (event.key === "Tab") setOpen(false);
    if (!next) return;
    event.preventDefault();
    next.focus();
  }

  // A press anywhere else, or Escape, closes the list.
  useEffect(() => {
    if (!open) return;
    const outside = (event: MouseEvent) => {
      if (!box.current?.contains(event.target as Node)) setOpen(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape") close();
    };
    document.addEventListener("mousedown", outside);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("mousedown", outside);
      document.removeEventListener("keydown", escape);
    };
  }, [open]);

  return (
    <div className="menu" ref={box}>
      <button
        type="button"
        className={quiet ? "quiet" : undefined}
        aria-label={name}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-disabled={disabled}
        ref={button}
        onKeyDown={buttonKeys}
        onClick={() => !disabled && setOpen(!open)}
      >
        {label}
      </button>
      {open && (
        <ul role="menu" aria-label={listLabel} ref={list} onKeyDown={listKeys}>
          {choices.map(([choice, choose]) => (
            <li key={choice} role="none">
              <button
                type="button"
                role={current === undefined ? "menuitem" : "menuitemradio"}
                aria-checked={current === undefined ? undefined : choice === current}
                tabIndex={-1}
                onClick={() => {
                  // The focus is back on the button before the choice opens anything, so that a
                  // question box can give it back there when it closes.
                  close();
                  choose();
                }}
              >
                {choice}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
