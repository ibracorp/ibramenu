import { useCallback, useEffect, useState } from "react";
import { getHealth, type Health } from "./api";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "loaded"; health: Health };

export function App() {
  const [state, setState] = useState<State>({ kind: "loading" });

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const health = await getHealth(signal);
      if (!signal?.aborted) setState({ kind: "loaded", health });
    } catch {
      if (!signal?.aborted) setState({ kind: "failed" });
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  return (
    <main>
      <h1>IBRAMENU</h1>
      <p>This is an early development version. There is nothing to manage yet.</p>
      <section aria-live="polite">
        <Status state={state} />
      </section>
      {state.kind === "failed" && (
        <button
          type="button"
          onClick={() => {
            setState({ kind: "loading" });
            void load();
          }}
        >
          Try again
        </button>
      )}
    </main>
  );
}

function Status({ state }: { state: State }) {
  if (state.kind === "loading") return <p>Checking the server…</p>;
  if (state.kind === "failed") return <p className="bad">The server does not answer.</p>;

  const healthy = state.health.status === "ok";
  return (
    <dl>
      <dt>Server</dt>
      <dd className="good">Running</dd>
      <dt>Database</dt>
      <dd className={healthy ? "good" : "bad"}>{healthy ? "Ready" : "Not available"}</dd>
      <dt>Version</dt>
      <dd>{state.health.version}</dd>
    </dl>
  );
}
