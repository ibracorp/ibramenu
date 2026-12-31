import type { ReactNode } from "react";
import { goTo } from "./address";

/**
 * A link to another page of IBRAMENU that does not load the site again. The
 * app shows the page whose address the browser has, and hears of a change
 * the way it hears of Back.
 */
export function PageLink({ to, label, children }: { to: string; label?: string; children: ReactNode }) {
  return (
    <a
      href={to}
      aria-label={label}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return;
        event.preventDefault();
        goTo(to);
      }}
    >
      {children}
    </a>
  );
}
