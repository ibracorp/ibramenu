import { useEffect, useRef, useState, type ReactNode } from "react";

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

/** One button that opens a short list of choices under it. */
export function Menu({ label, name, listLabel, choices, current, quiet, disabled }: MenuProps) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);

  // A press anywhere else, or Escape, closes the list.
  useEffect(() => {
    if (!open) return;
    const outside = (event: MouseEvent) => {
      if (!box.current?.contains(event.target as Node)) setOpen(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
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
        onClick={() => !disabled && setOpen(!open)}
      >
        {label}
      </button>
      {open && (
        <ul role="menu" aria-label={listLabel}>
          {choices.map(([choice, choose]) => (
            <li key={choice} role="none">
              <button
                type="button"
                role={current === undefined ? "menuitem" : "menuitemradio"}
                aria-checked={current === undefined ? undefined : choice === current}
                onClick={() => {
                  setOpen(false);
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
