import { createContext } from "react";

/** True when this IBRAMENU is a demo, whose servers are made up. */
export const DemoContext = createContext(false);

/** Stands where a real server would be added, which a demo doesn't do. */
export function NotInDemo({ id, heading, children }: { id: string; heading: string; children: string }) {
  return (
    <section aria-labelledby={id}>
      <h2 id={id}>{heading}</h2>
      <p className="muted">{children}</p>
    </section>
  );
}
