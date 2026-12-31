import { useEffect, useState, type ReactNode } from "react";

interface PageHeadProps {
  title: string;
  /** What the button says, such as "Add a server". Without it, the page has no button. */
  add?: string;
  /** Whether the form starts open, as it does while there is nothing to list yet. */
  startOpen?: boolean;
  /** Other things beside the heading, such as a choice of server. */
  extra?: ReactNode;
  /** What stands between the heading and the form, such as the line that says nothing is listed yet. */
  note?: ReactNode;
  /** The form that the button opens, shown right under the heading. */
  children?: ReactNode;
}

/**
 * The heading of a page, with the button that adds to what the page lists. The form that the
 * button opens sits under the heading and stays closed until it is asked for, so that the list
 * comes first and nobody scrolls past it to add one more.
 */
export function PageHead({ title, add, startOpen = false, extra, note, children }: PageHeadProps) {
  // An address that ends in #add opens the form: the quick search's "Add a server" leads here.
  const [chosen, setChosen] = useState<boolean | undefined>(() => (add && window.location.hash === "#add" ? true : undefined));
  useEffect(() => {
    // The address no longer asks for it, so a reload shows the page as usual.
    if (window.location.hash === "#add") window.history.replaceState(null, "", window.location.pathname);
  }, []);
  // A form that started open stays open once the first one is added: its answer may still be on it.
  useEffect(() => {
    if (startOpen) setChosen((before) => before ?? true);
  }, [startOpen]);
  const open = chosen ?? startOpen;
  return (
    <>
      <div className="row page-head">
        <h1>{title}</h1>
        {extra}
        {add && children && (
          <button type="button" className={open ? undefined : "main"} aria-expanded={open} onClick={() => setChosen(!open)}>
            {add}
          </button>
        )}
      </div>
      {note}
      {add && open && children && <div className="adding">{children}</div>}
    </>
  );
}
