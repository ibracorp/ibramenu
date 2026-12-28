import { useCallback, useEffect, useState } from "react";
import { AccountPage } from "./AccountPage";
import { ActivityPage } from "./ActivityPage";
import { getSession, signOut, type Session } from "./api";
import { LinuxPage } from "./LinuxPage";
import { ProxmoxPage } from "./ProxmoxPage";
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
  // The pages have addresses of their own, so that Back and a reload work.
  const [path, setPath] = useState(window.location.pathname);
  const page = path === "/activity" || path === "/linux" || path === "/account" ? path : "/";

  useEffect(() => {
    const moved = () => setPath(window.location.pathname);
    window.addEventListener("popstate", moved);
    return () => window.removeEventListener("popstate", moved);
  }, []);

  const link = (to: string, name: string) => (
    <a
      href={to}
      aria-current={page === to ? "page" : undefined}
      onClick={(event) => {
        event.preventDefault();
        window.history.pushState(null, "", to);
        setPath(to);
      }}
    >
      {name}
    </a>
  );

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
        <nav aria-label="Pages">
          {link("/", "Proxmox")}
          {link("/linux", "Linux servers")}
          {link("/activity", "Activity")}
          {link("/account", "Account")}
        </nav>
        <span className="name">{name}</span>
        <button type="button" onClick={() => void leave()}>
          Sign out
        </button>
      </header>
      <main className="wide">
        {problem && (
          <p role="alert" className="bad">
            {problem}
          </p>
        )}
        {page === "/activity" ? (
          <ActivityPage />
        ) : page === "/linux" ? (
          <LinuxPage />
        ) : page === "/account" ? (
          <AccountPage />
        ) : (
          <ProxmoxPage />
        )}
        <p className="muted">IBRAMENU {version}, an early development version.</p>
      </main>
    </>
  );
}
