import { useCallback, useEffect, useState } from "react";
import { getSession, signOut, type Session } from "./api";
import { SetupPage } from "./SetupPage";
import { SignInPage } from "./SignInPage";

export function App() {
  const [session, setSession] = useState<Session>();
  const [problem, setProblem] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const current = await getSession(signal);
      if (!signal?.aborted) setSession(current);
    } catch (error) {
      if (!signal?.aborted) setProblem((error as Error).message);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  if (!session) {
    return (
      <main>
        <h1>IBRAMENU</h1>
        {problem ? (
          <>
            <p role="alert" className="bad">
              {problem}
            </p>
            <button
              type="button"
              onClick={() => {
                setProblem("");
                void load();
              }}
            >
              Try again
            </button>
          </>
        ) : (
          <p role="status">Loading…</p>
        )}
      </main>
    );
  }
  if (session.state === "setup") return <SetupPage onDone={setSession} />;
  if (session.state === "signed-out") return <SignInPage onDone={setSession} />;
  return <HomePage name={session.name} version={session.version} onSignOut={setSession} />;
}

interface HomeProps {
  name: string;
  version: string;
  onSignOut: (session: Session) => void;
}

function HomePage({ name, version, onSignOut }: HomeProps) {
  const [problem, setProblem] = useState("");

  async function leave() {
    try {
      onSignOut(await signOut());
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <>
      <header>
        <strong>IBRAMENU</strong>
        <span className="name">{name}</span>
        <button type="button" onClick={() => void leave()}>
          Sign out
        </button>
      </header>
      <main>
        {problem && (
          <p role="alert" className="bad">
            {problem}
          </p>
        )}
        <h1>Nothing to manage yet</h1>
        <p>This is an early development version. Connecting a Proxmox server comes next.</p>
        <p className="muted">Version {version}</p>
      </main>
    </>
  );
}
