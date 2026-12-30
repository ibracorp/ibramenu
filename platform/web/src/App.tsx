import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from "react";
import { AccountPage } from "./AccountPage";
import { ActivityPage } from "./ActivityPage";
import { AlertsPage } from "./AlertsPage";
import { CreatePage } from "./CreatePage";
import { DemoContext } from "./Demo";
import { AppsPage } from "./AppsPage";
import { BackupPage } from "./BackupPage";
import { BackupServerPage } from "./BackupServerPage";
import { getSession, signedOutEvent, signOut, type Session } from "./api";
import { Entrance, Footer, Icon, Mark } from "./Brand";
import { LinuxPage } from "./LinuxPage";
import { MaintenancePage } from "./MaintenancePage";
import { OverviewPage } from "./OverviewPage";
import { PageError } from "./PageError";
import { ProxmoxPage } from "./ProxmoxPage";
import { roleWords, RoleContext, type Role } from "./Role";
import { SetupPage } from "./SetupPage";
import { SignInPage } from "./SignInPage";
import { TourContext, useTour, Walkthrough } from "./Tour";
import { UpdateNotice, type NewerVersion } from "./UpdateNotice";

export function App() {
  const [session, setSession] = useState<Session>();
  const [problem, setProblem] = useState("");
  // True when the session ended while the person was using a page.
  const [ended, setEnded] = useState(false);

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

  // A session runs out, or is ended from another device. The next answer of
  // the server says so, and the person signs in again and lands on the same page.
  useEffect(() => {
    const signedOut = () => {
      setEnded(true);
      setSession((now) => (now?.state === "signed-in" ? { state: "signed-out", demo: now.demo } : now));
    };
    window.addEventListener(signedOutEvent, signedOut);
    return () => window.removeEventListener(signedOutEvent, signedOut);
  }, []);

  const signedIn = session?.state === "signed-in";
  useEffect(() => {
    if (signedIn) setEnded(false);
    // The pages name themselves in the browser's tab. Outside them it is just the product.
    else document.title = "IBRAMENU";
  }, [signedIn]);

  if (!session) {
    return (
      <Entrance>
        <h1 className="hidden">IBRAMENU</h1>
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
      </Entrance>
    );
  }
  if (session.state === "setup") return <SetupPage onDone={setSession} />;
  if (session.state === "signed-out") return <SignInPage onDone={setSession} demo={session.demo} ended={ended} />;
  // An answer without a role comes from an older server, where everyone could do everything.
  // What a person may really do is decided by the server for every request.
  const role = session.role ?? "admin";
  return (
    <RoleContext value={role}>
      <HomePage
        name={session.name}
        role={role}
        version={session.version}
        demo={!!session.demo}
        tour={session.tour ?? "done"}
        update={session.update}
        onSignOut={setSession}
      />
    </RoleContext>
  );
}

interface HomeProps {
  name: string;
  /** What the person may do. The pages leave out the rest. */
  role: Role;
  version: string;
  /** True when this IBRAMENU is a demo with made-up servers. */
  demo: boolean;
  /** Whether the first look around still opens for this person. */
  tour: "new" | "guide" | "done";
  /** A newer version that has been released. The server only tells administrators. */
  update?: NewerVersion;
  onSignOut: (session: Session) => void;
}

function HomePage({ name, role, version, demo, tour: tourAtFirst, update, onSignOut }: HomeProps) {
  const [problem, setProblem] = useState("");
  const { state: tourState, set: setTourState } = useTour(tourAtFirst, demo);
  const tour = useMemo(() => ({ state: tourState, set: setTourState }), [tourState, setTourState]);
  // The entries of the menu that the tour is talking about.
  const [pointed, setPointed] = useState<string[]>([]);
  // The pages have addresses of their own, so that Back and a reload work.
  const [path, setPath] = useState(window.location.pathname);
  const page =
    path === "/proxmox" ||
    path === "/activity" ||
    path === "/linux" ||
    path === "/apps" ||
    path === "/maintenance" ||
    path === "/alerts" ||
    path === "/account" ||
    path === "/backup" ||
    path === "/create" ||
    path === "/backup-server"
      ? path
      : "/";

  // The browser's tab and history name the page.
  useEffect(() => {
    document.title = `${pageNames[page]} · IBRAMENU`;
  }, [page]);

  // Someone who can't see the page hears that it changed: the keyboard moves
  // to the new page's heading. Not on the first page, and not while the tour speaks.
  const content = useRef<HTMLElement>(null);
  const shown = useRef(page);
  useEffect(() => {
    if (shown.current === page) return;
    shown.current = page;
    if (document.activeElement?.closest('[role="dialog"]')) return;
    const heading = content.current?.querySelector("h1") ?? content.current;
    if (!heading) return;
    heading.tabIndex = -1;
    heading.focus({ preventScroll: true });
    window.scrollTo?.(0, 0);
  }, [page]);

  useEffect(() => {
    const moved = () => setPath(window.location.pathname);
    window.addEventListener("popstate", moved);
    return () => window.removeEventListener("popstate", moved);
  }, []);

  const show = useCallback((to: string) => {
    if (window.location.pathname !== to) window.history.pushState(null, "", to);
    setPath(to);
  }, []);

  function go(event: MouseEvent, to: string) {
    event.preventDefault();
    show(to);
  }

  // On a phone the menu scrolls sideways, so what the tour talks about is brought into view.
  useEffect(() => {
    if (pointed.length > 0) document.querySelector("nav a.pointed")?.scrollIntoView?.({ block: "nearest", inline: "center" });
  }, [pointed]);

  // The Backup page is reached from the Account page, so that one stays marked.
  const marked = page === "/backup" ? "/account" : page;
  const link = (to: string, name: string, icon: Parameters<typeof Icon>[0]["name"]) => (
    <a
      href={to}
      aria-current={marked === to ? "page" : undefined}
      className={pointed.includes(to) ? "pointed" : undefined}
      onClick={(event) => go(event, to)}
    >
      <Icon name={icon} />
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
    <DemoContext value={demo}>
      <TourContext value={tour}>
        <a
          className="skip"
          href="#content"
          onClick={(event) => {
            event.preventDefault();
            content.current?.focus();
          }}
        >
          Skip to content
        </a>
        <header>
          <a className="brand" href="/" onClick={(event) => go(event, "/")}>
            <Mark />
            IBRAMENU
          </a>
          <nav aria-label="Pages">
            {link("/", "Home", "home")}
            {link("/proxmox", "Proxmox", "proxmox")}
            {link("/backup-server", "Backup Server", "backups")}
            {role === "admin" && link("/create", "Create", "add")}
            {link("/linux", "Linux servers", "linux")}
            {link("/apps", "Apps", "apps")}
            {link("/maintenance", "Maintenance", "schedule")}
            {link("/alerts", "Alerts", "alerts")}
            {link("/activity", "Activity", "activity")}
            {link("/account", "Account", "account")}
          </nav>
          <span className="name">
            {name}
            {role !== "admin" && <span className="note">{roleWords[role]}</span>}
          </span>
          <button type="button" onClick={() => void leave()}>
            Sign out
          </button>
        </header>
        {demo && (
          <p className="demo">
            <strong>Demo</strong> These servers and apps are made up. Try anything: nothing reaches a real machine, and
            it all resets when the demo restarts.
          </p>
        )}
        {update && <UpdateNotice update={update} />}
        <main className="wide" id="content" tabIndex={-1} ref={content}>
          {problem && (
            <p role="alert" className="bad">
              {problem}
            </p>
          )}
          <PageError key={page}>
            {page === "/activity" ? (
              <ActivityPage />
            ) : page === "/linux" ? (
              <LinuxPage />
            ) : page === "/create" ? (
              <CreatePage />
            ) : page === "/apps" ? (
              <AppsPage />
            ) : page === "/maintenance" ? (
              <MaintenancePage />
            ) : page === "/backup" ? (
              <BackupPage />
            ) : page === "/alerts" ? (
              <AlertsPage />
            ) : page === "/account" ? (
              <AccountPage name={name} />
            ) : page === "/backup-server" ? (
              <BackupServerPage />
            ) : page === "/proxmox" ? (
              <ProxmoxPage />
            ) : (
              <OverviewPage />
            )}
          </PageError>
        </main>
        {tourState === "new" && <Walkthrough name={name} role={role} onShow={show} onMark={setPointed} />}
        <Footer version={version} />
      </TourContext>
    </DemoContext>
  );
}

/** What the browser's tab calls each page. */
const pageNames: Record<string, string> = {
  "/": "Home",
  "/proxmox": "Proxmox",
  "/backup-server": "Backup Server",
  "/create": "Create",
  "/linux": "Linux servers",
  "/apps": "Apps",
  "/maintenance": "Maintenance",
  "/alerts": "Alerts",
  "/activity": "Activity",
  "/account": "Account",
  "/backup": "Backup",
};
