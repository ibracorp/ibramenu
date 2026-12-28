import type { ReactNode } from "react";

/**
 * A link to another page of IBRAMENU that does not load the site again. The
 * app shows the page whose address the browser has, and hears of a change
 * the way it hears of Back.
 */
export function PageLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <a
      href={to}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return;
        event.preventDefault();
        window.history.pushState(null, "", to);
        window.dispatchEvent(new PopStateEvent("popstate"));
      }}
    >
      {children}
    </a>
  );
}
