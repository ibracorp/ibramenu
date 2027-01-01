import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from "react";
import { goTo, parts, useArrivals, usePath } from "./address";
import { AccountPage } from "./AccountPage";
import { ActivityPage } from "./ActivityPage";
import { AlertsPage } from "./AlertsPage";
import { CreatePage } from "./CreatePage";
import { DemoContext, DemoStrip } from "./Demo";
import { AppsPage } from "./AppsPage";
import { BackupPage } from "./BackupPage";
import { BackupServerPage } from "./BackupServerPage";
import { getSession, hasNews, inputEvents, quietMinutes, signedOutEvent, signOut, toldSecondsAgo, type Session } from "./api";
import { Entrance, Footer, Icon, Mark } from "./Brand";
import { HelpPage } from "./HelpPage";
import { LinuxPage } from "./LinuxPage";
import { MaintenancePage } from "./MaintenancePage";
import { OverviewPage } from "./OverviewPage";
import { PageError } from "./PageError";
import { useLabelledTables } from "./phoneTables";
import { ProxmoxPage } from "./ProxmoxPage";
import { roleWords, RoleContext, type Role } from "./Role";
import { forgetAll } from "./remember";
import { forgetSearch, Search, searchKeys } from "./Search";
import { ThemeSwitch } from "./ThemeSwitch";
import { SetupPage } from "./SetupPage";
import { SignInPage } from "./SignInPage";
import { TourContext, useTour, Walkthrough } from "./Tour";
import { UpdateNotice, type NewerVersion } from "./UpdateNotice";

/** The search words, filters and results of one person are not left for the next. */
function forget() {
  forgetAll();
  forgetSearch();
}

export function App() {
  const [session, setSession] = useState<Session>();
  const [problem, setProblem] = useState("");
  // True when the session ended while a page was open. A number: it ended
  // because the person did nothing for that many minutes.
  const [ended, setEnded] = useState<boolean | number>(false);
  const signOutAfter = session?.state === "signed-in" ? session.signOutAfter : undefined;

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
      forget();
      // A page's request that was still under way says the same a moment later: the first word stands.
      const why = signOutAfter !== undefined && quietMinutes() >= signOutAfter ? signOutAfter : true;
      setEnded((before) => (before === false ? why : before));
      setSession((now) => (now?.state === "signed-in" ? { state: "signed-out", demo: now.demo } : now));
    };
    window.addEventListener(signedOutEvent, signedOut);
    return () => window.removeEventListener(signedOutEvent, signedOut);
  }, [signOutAfter]);

  // With sign-out after a quiet period, the server has to hear that the
  // person is still here, also on a page that asks it nothing by itself:
  // a second after they do something, if it wasn't told in the last 20
  // seconds, and otherwise every half minute. The same question notices
  // that the session has ended.
  useEffect(() => {
    if (signOutAfter === undefined) return;
    const ask = () =>
      getSession().then(
        (now) => now.state === "signed-in" || window.dispatchEvent(new Event(signedOutEvent)),
        () => {}, // the server can't be reached: the page in front says so
      );
    let soon: number | undefined;
    const touched = () => {
      if (soon !== undefined || toldSecondsAgo() < 20) return;
      soon = window.setTimeout(() => {
        soon = undefined;
        if (hasNews()) void ask();
      }, 1000);
    };
    for (const event of inputEvents) window.addEventListener(event, touched, { passive: true });
    const timer = window.setInterval(() => {
      if (hasNews() || quietMinutes() >= signOutAfter) void ask();
    }, 30_000);
    return () => {
      for (const event of inputEvents) window.removeEventListener(event, touched);
      window.clearInterval(timer);
      window.clearTimeout(soon);
    };
  }, [signOutAfter]);

  const signedIn = session?.state === "signed-in";
  useEffect(() => {
    // The pages name themselves in the browser's tab. Outside them it is just the product.
    if (!signedIn) document.title = "IBRAMENU";
  }, [signedIn]);
  // Signing in again puts the "you were signed out" message away. It is done
  // here and not in an effect of being signed in: an effect that was still
  // waiting when the session ended ran after it and wiped the message.
  const signedInAgain = useCallback((next: Session) => {
    setEnded(false);
    setSession(next);
  }, []);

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
          <p role="status" className="working">Loading…</p>
        )}
      </Entrance>
    );
  }
  if (session.state === "setup") return <SetupPage onDone={setSession} />;
  if (session.state === "signed-out") return <SignInPage onDone={signedInAgain} demo={session.demo} ended={ended} />;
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
        demoEnds={session.demo?.ends}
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
  /** When a visitor's own demo resets, in milliseconds since 1970. */
  demoEnds?: number;
  /** Whether the first look around still opens for this person. */
  tour: "new" | "guide" | "done";
  /** A newer version that has been released. The server only tells administrators. */
  update?: NewerVersion;
  onSignOut: (session: Session) => void;
}

/** A page of a section, as a tab under the bar. */
interface Tab {
  to: string;
  name: string;
  /** Only an administrator sees it. */
  admin?: boolean;
}

/** An entry of the menu. A section with several pages shows them as tabs under the bar. */
interface Section {
  to: string;
  name: string;
  icon: Parameters<typeof Icon>[0]["name"];
  /** On a phone, the entry is behind "More". */
  more?: boolean;
  tabs?: Tab[];
}

/**
 * The menu. Pages that belong together share one entry, so that the bar fits
 * a laptop and the bar at the bottom of a phone has room for a thumb.
 */
export const sections: Section[] = [
  { to: "/", name: "Home", icon: "home" },
  {
    to: "/proxmox",
    name: "Proxmox",
    icon: "proxmox",
    tabs: [
      { to: "/proxmox", name: "Servers" },
      { to: "/create", name: "Create", admin: true },
      { to: "/backup-server", name: "Backup Server" },
    ],
  },
  { to: "/linux", name: "Linux servers", icon: "linux" },
  { to: "/apps", name: "Apps", icon: "apps" },
  { to: "/maintenance", name: "Maintenance", icon: "schedule", more: true },
  { to: "/activity", name: "Activity", icon: "activity", more: true },
  {
    to: "/account",
    name: "Settings",
    icon: "settings",
    more: true,
    tabs: [
      { to: "/account", name: "Account" },
      { to: "/alerts", name: "Alerts" },
      { to: "/backup", name: "Backup" },
      { to: "/help", name: "Help" },
    ],
  },
];

const pagesOf = (section: Section) => section.tabs?.map((tab) => tab.to) ?? [section.to];

function HomePage({ name, role, version, demo, demoEnds, tour: tourAtFirst, update, onSignOut }: HomeProps) {
  const [problem, setProblem] = useState("");
  const { state: tourState, set: setTourState } = useTour(tourAtFirst, demo);
  const tour = useMemo(() => ({ state: tourState, set: setTourState }), [tourState, setTourState]);
  // The pages that the tour is talking about.
  const [pointed, setPointed] = useState<string[]>([]);
  // On a phone, the entries that don't fit the bar open from "More".
  const [more, setMore] = useState(false);
  const menu = useRef<HTMLElement>(null);
  // The pages have addresses of their own, so that Back and a reload work. What follows the
  // page's name in the address is for the page itself: a server, and what is open for it.
  const path = usePath();
  const first = `/${parts(path)[0] ?? ""}`;
  const section = sections.find((entry) => pagesOf(entry).includes(first)) ?? sections[0]!;
  const page = section === sections[0] ? "/" : first;
  const tabs = (section.tabs ?? []).filter((tab) => !tab.admin || role === "admin");
  // The quick search can show a page from its start again, to open something on it.
  const arrivals = useArrivals();
  const [searching, setSearching] = useState(false);
  // The pages as the search lists them: every entry of the menu, and every tab under its entry.
  const searchPages = useMemo(
    () =>
      sections.flatMap((entry) =>
        entry.tabs
          ? entry.tabs
              .filter((tab) => !tab.admin || role === "admin")
              .map((tab) => ({ to: tab.to, name: tab.name === "Servers" ? `${entry.name} servers` : tab.name, under: entry.name }))
          : [{ to: entry.to, name: entry.name }],
      ),
    [role],
  );

  // Ctrl+K (Command+K on a Mac) opens the search from anywhere. So does "/", unless something is being typed.
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      const typing = (event.target as HTMLElement | null)?.closest?.("input, textarea, select, [contenteditable]");
      const slash = event.key === "/" && !event.ctrlKey && !event.metaKey && !event.altKey && !typing;
      if (!slash && !((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === "k")) return;
      event.preventDefault();
      setMore(false);
      setSearching((open) => slash || !open);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, []);

  useLabelledTables();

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

  function go(event: MouseEvent, to: string) {
    setMore(false);
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return;
    event.preventDefault();
    goTo(to);
  }

  // "More" closes like any menu: with Escape, or with a tap beside it.
  useEffect(() => {
    if (!more) return;
    const key = (event: KeyboardEvent) => {
      if (event.key === "Escape") setMore(false);
    };
    const tap = (event: PointerEvent) => {
      if (!menu.current?.contains(event.target as Node)) setMore(false);
    };
    window.addEventListener("keydown", key);
    window.addEventListener("pointerdown", tap);
    return () => {
      window.removeEventListener("keydown", key);
      window.removeEventListener("pointerdown", tap);
    };
  }, [more]);

  const isPointed = (entry: Section) => pagesOf(entry).some((to) => pointed.includes(to));
  const link = (entry: Section) => (
    <a
      key={entry.to}
      href={entry.to}
      aria-current={entry === section ? "page" : undefined}
      className={isPointed(entry) ? "pointed" : undefined}
      onClick={(event) => go(event, entry.to)}
    >
      <Icon name={entry.icon} />
      {entry.name}
    </a>
  );
  const behindMore = sections.filter((entry) => entry.more);

  async function leave() {
    try {
      const next = await signOut();
      forget();
      onSignOut(next);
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
          <nav aria-label="Pages" className={more ? "pages open" : "pages"} ref={menu}>
            {sections.filter((entry) => !entry.more).map(link)}
            <div className="more" id="more-pages">
              {behindMore.map(link)}
            </div>
            <button
              type="button"
              className={
                "more-button" +
                (behindMore.includes(section) ? " current" : "") +
                (behindMore.some(isPointed) ? " pointed" : "")
              }
              aria-expanded={more}
              aria-controls="more-pages"
              onClick={() => setMore(!more)}
            >
              <Icon name="more" />
              More
            </button>
          </nav>
          <button type="button" className="search-button" aria-label="Search" aria-keyshortcuts="Control+K Meta+K" aria-haspopup="dialog" onClick={() => setSearching(true)}>
            <Icon name="search" />
            <span>Search</span>
            <kbd>{searchKeys()}</kbd>
          </button>
          <ThemeSwitch />
          <span className="name">
            {name}
            {role !== "admin" && <span className="note">{roleWords[role]}</span>}
          </span>
          <button type="button" onClick={() => void leave()}>
            Sign out
          </button>
        </header>
        {demo && <DemoStrip ends={demoEnds} />}
        {tabs.length > 1 && (
          <nav aria-label={section.name} className="tabs">
            {tabs.map((tab) => (
              <a
                key={tab.to}
                href={tab.to}
                aria-current={page === tab.to ? "page" : undefined}
                className={pointed.includes(tab.to) ? "pointed" : undefined}
                onClick={(event) => go(event, tab.to)}
              >
                {tab.name}
              </a>
            ))}
          </nav>
        )}
        {update && <UpdateNotice update={update} />}
        <main className="wide" id="content" tabIndex={-1} ref={content}>
          {problem && (
            <p role="alert" className="bad">
              {problem}
            </p>
          )}
          <PageError key={`${page} ${arrivals}`}>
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
            ) : page === "/help" ? (
              <HelpPage version={version} />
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
        {searching && <Search pages={searchPages} onClose={() => setSearching(false)} onSignOut={() => void leave()} />}
        {tourState === "new" && <Walkthrough name={name} role={role} onShow={goTo} onMark={setPointed} />}
        <Footer version={version} onHelp={(event) => go(event, "/help")} />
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
  "/help": "Help",
};
