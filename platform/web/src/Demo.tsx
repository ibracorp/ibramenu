import { createContext, useEffect, useState } from "react";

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

/**
 * The strip under the top bar of a demo. A demo that was started for one
 * visitor of a public demo says when it resets, and loads the start page
 * again when it has.
 */
export function DemoStrip({ ends }: { ends?: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (ends === undefined) return;
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, [ends]);
  const over = ends !== undefined && now >= ends;
  useEffect(() => {
    if (over) window.location.reload();
  }, [over]);

  if (ends === undefined) {
    return (
      <aside className="demo" aria-label="About this demo">
        <strong>Demo</strong> These servers and apps are made up. Try anything: nothing reaches a real machine, and it
        all resets when the demo restarts.
      </aside>
    );
  }
  const minutes = Math.max(1, Math.ceil((ends - now) / 60_000));
  return (
    <aside className="demo" aria-label="About this demo">
      <strong>Demo</strong> Made-up servers, and yours alone: try anything. It resets in {minutes}{" "}
      {minutes === 1 ? "minute" : "minutes"}.{" "}
      <a href="https://github.com/ibracorp/ibramenu#readme" target="_blank" rel="noreferrer">
        Install IBRAMENU
      </a>{" "}
      ·{" "}
      <a href="https://discord.gg/VWAG7rZ" target="_blank" rel="noreferrer">
        Discord
      </a>
    </aside>
  );
}
