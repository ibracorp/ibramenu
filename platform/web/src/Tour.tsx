import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { getTour, setTour, type TourState, type TourStep } from "./api";
import { DemoContext } from "./Demo";
import { PageLink } from "./PageLink";
import { roleWords, useCan, type Role } from "./Role";

/**
 * The first look around. A new person gets a short tour of the pages, and an
 * administrator then finds a list of what is left to set up on the home page.
 * Both go away for good once the person is done with them, and the tour can
 * be taken again from the Account page.
 */
export const TourContext = createContext<{ state: TourState; set: (state: TourState) => void }>({
  state: "done",
  set: () => {},
});

/** Everyone in a demo shares one account, so there each browser remembers the tour for itself. */
const demoKey = "ibramenu-demo-tour";

function remembered(): string | null {
  try {
    return window.localStorage.getItem(demoKey);
  } catch {
    return null;
  }
}

/** Keeps how far the person is. start is what the server said when they signed in. */
export function useTour(start: TourState, demo: boolean) {
  const [state, setState] = useState<TourState>(() => (demo && remembered() === "done" ? "done" : start));
  const set = useCallback(
    (next: TourState) => {
      setState(next);
      if (demo) {
        try {
          window.localStorage.setItem(demoKey, next);
        } catch {
          // A browser that keeps nothing shows the tour again next time.
        }
        return;
      }
      // If this isn't saved, the tour opens once more at the next sign-in. That is no reason to interrupt.
      setTour(next).catch(() => {});
    },
    [demo],
  );
  return { state, set };
}

interface Stop {
  /** The page that is shown behind the tour. */
  page: string;
  /** The entries of the menu that this stop is about. */
  marks: string[];
  title: string;
  text: string;
}

function stops(name: string, role: Role, demo: boolean): Stop[] {
  const admin = role === "admin";
  return [
    {
      page: "/",
      marks: [],
      title: `Welcome to IBRAMENU, ${name}`,
      text:
        "IBRAMENU manages your homelab from one place: Proxmox, Linux servers, Docker and apps. This quick tour shows you where everything is. It takes about a minute." +
        (demo ? " The servers in this demo are made up, so you can try anything." : ""),
    },
    {
      page: "/",
      marks: ["/"],
      title: "Home",
      text: "Start here each time. Home shows the health of every server, pending updates and backups at a glance, with anything that needs attention at the top.",
    },
    {
      page: "/proxmox",
      marks: admin ? ["/proxmox", "/backup-server", "/create"] : ["/proxmox", "/backup-server"],
      title: "Proxmox",
      text:
        "Your nodes, containers and virtual machines: start and stop guests, take snapshots, run and restore backups. The tabs at the top lead to Backup Server, which shows what's on a Proxmox Backup Server" +
        (admin ? ", and to Create, which builds new containers and virtual machines." : "."),
    },
    {
      page: "/linux",
      marks: ["/linux"],
      title: "Linux servers",
      text: "Debian and Ubuntu servers, each managed through a small agent: pending updates, services, Docker containers and a week of usage graphs.",
    },
    {
      page: "/apps",
      marks: ["/apps"],
      title: "Apps",
      text: "A catalogue of apps to install on any Linux server that runs Docker. Update them from here, and undo an update that goes wrong.",
    },
    {
      page: "/maintenance",
      marks: ["/maintenance", "/alerts"],
      title: "Maintenance and Alerts",
      text: "Maintenance runs things on a schedule: health checks, update windows and workflows, each with a report. Alerts, under Settings, tells you on your phone, in a chat or by email when something needs attention.",
    },
    {
      page: "/activity",
      marks: ["/activity", "/account"],
      title: "Activity and Settings",
      text:
        "Activity records what ran and who did what. Settings has your account, with your password and two-factor codes" +
        (admin ? ", the people who can sign in, and IBRAMENU's own backup." : "."),
    },
  ];
}

interface WalkthroughProps {
  name: string;
  role: Role;
  /** Shows a page behind the tour. */
  onShow: (page: string) => void;
  /** Tells the menu which entries the current stop is about. */
  onMark: (marks: string[]) => void;
}

/** The tour itself: a small panel that goes from page to page and never blocks the page behind it. */
export function Walkthrough({ name, role, onShow, onMark }: WalkthroughProps) {
  const demo = useContext(DemoContext);
  const { set } = useContext(TourContext);
  const [at, setAt] = useState(0);
  // Only an administrator can connect a server, so only they are asked to.
  const [connected, setConnected] = useState<boolean>();
  const title = useRef<HTMLHeadingElement>(null);
  const list = stops(name, role, demo);
  const last = at === list.length;
  const admin = role === "admin";

  useEffect(() => {
    if (!admin || demo) return;
    const controller = new AbortController();
    getTour(controller.signal)
      .then((tour) => setConnected(tour.steps.some((step) => step.id === "server" && step.done)))
      .catch(() => {});
    return () => controller.abort();
  }, [admin, demo]);

  const stop = list[at];
  const page = stop?.page;
  const marks = stop?.marks.join(" ") ?? "";
  useEffect(() => {
    if (page) onShow(page);
    onMark(marks ? marks.split(" ") : []);
    // A screen reader hears each stop, and the keyboard carries on from it.
    title.current?.focus();
  }, [at, page, marks, onShow, onMark]);
  useEffect(() => () => onMark([]), [onMark]);

  // An administrator of a real installation goes on to the list on the home page.
  const end = useCallback(
    (page?: string) => {
      set(admin && !demo ? "guide" : "done");
      if (page) onShow(page);
    },
    [admin, demo, set, onShow],
  );

  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (event.key === "Escape") end();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [end]);

  const again = "You can take this tour again from the Account page.";
  return (
    <section className="tour" role="dialog" aria-labelledby="tour-title">
      <p className="muted count">
        {last ? "Tour" : `Tour, ${at + 1} of ${list.length}`}
        <button type="button" className="quiet" onClick={() => end()}>
          {last ? "Close" : "Skip the tour"}
        </button>
      </p>
      {stop ? (
        <>
          <h2 id="tour-title" tabIndex={-1} ref={title}>
            {stop.title}
          </h2>
          <p>{stop.text}</p>
          <div className="row">
            {at > 0 && (
              <button type="button" onClick={() => setAt(at - 1)}>
                Back
              </button>
            )}
            <button type="button" className="main" onClick={() => setAt(at + 1)}>
              {at === 0 ? "Start the tour" : "Next"}
            </button>
          </div>
        </>
      ) : admin && !demo && !connected ? (
        <>
          <h2 id="tour-title" tabIndex={-1} ref={title}>
            Connect your first server
          </h2>
          <p>That's the tour. Everything starts with a server, and each kind takes one command that IBRAMENU writes for you:</p>
          <ul>
            <li>
              <strong>Proxmox:</strong> paste the command into your node's shell as root, then paste the setup code it shows back into IBRAMENU.
            </li>
            <li>
              <strong>Linux:</strong> run the command on the server as root or with sudo. It installs the agent, and the server shows up by itself.
            </li>
          </ul>
          <p className="muted">Home keeps a short list of what else is worth setting up. {again}</p>
          <div className="row">
            <button type="button" className="main" onClick={() => end("/proxmox")}>
              Connect a Proxmox server
            </button>
            <button type="button" onClick={() => end("/linux")}>
              Add a Linux server
            </button>
          </div>
        </>
      ) : (
        <>
          <h2 id="tour-title" tabIndex={-1} ref={title}>
            That's the tour
          </h2>
          {admin ? (
            <p>
              {demo
                ? "Have a look around and try anything. Nothing here reaches a real machine."
                : "Home keeps a short list of what else is worth setting up, such as two-factor codes and alerts."}
            </p>
          ) : (
            <p>
              Your role is <strong>{roleWords[role].toLowerCase()}</strong>, so the pages only offer what you can do.{" "}
              {role === "viewer"
                ? "You can see everything, and change nothing but your own password and two-factor codes."
                : "You can run what's connected: start and stop guests, containers and services, take snapshots and backups, and install updates."}{" "}
              An administrator connects servers and manages people.
            </p>
          )}
          <p className="muted">{again}</p>
          <div className="row">
            <button type="button" onClick={() => setAt(at - 1)}>
              Back
            </button>
            <button type="button" className="main" onClick={() => end("/")}>
              Done
            </button>
          </div>
        </>
      )}
    </section>
  );
}

const guide: Record<TourStep["id"], { title: string; text: string; to: string; link: string }> = {
  server: {
    title: "Connect your first server",
    text: "Each kind takes one command that IBRAMENU writes for you.",
    to: "/proxmox",
    link: "Connect a Proxmox server",
  },
  "two-factor": {
    title: "Turn on two-factor codes",
    text: "Protect your sign-in with a code from an authenticator app.",
    to: "/account",
    link: "Open Account",
  },
  schedule: {
    title: "Schedule a regular check",
    text: "Let IBRAMENU check health, updates and backups by itself, and keep a report.",
    to: "/maintenance",
    link: "Open Maintenance",
  },
  alerts: {
    title: "Set up alerts",
    text: "Hear about problems on your phone, in a chat or by email.",
    to: "/alerts",
    link: "Open Alerts",
  },
  backup: {
    title: "Back up IBRAMENU",
    text: "Turn on scheduled backups, or download one encrypted file with your connections and settings, in case this server is lost.",
    to: "/backup",
    link: "Open Backup",
  },
};

/**
 * What is left to set up, on the home page of an administrator who has seen
 * the tour. Each line is ticked by what is really there, and the list stays
 * until they hide it.
 */
export function GettingStarted() {
  const can = useCan();
  const demo = useContext(DemoContext);
  const { state, set } = useContext(TourContext);
  const [steps, setSteps] = useState<TourStep[]>();
  const shown = state === "guide" && can.admin && !demo;

  useEffect(() => {
    if (!shown) return;
    const controller = new AbortController();
    getTour(controller.signal)
      .then((tour) => setSteps(tour.steps))
      .catch(() => {});
    return () => controller.abort();
  }, [shown]);

  // Without the steps there is nothing to say, and the page is fine without the list.
  if (!shown || !steps || steps.length === 0) return null;
  const left = steps.filter((step) => !step.done).length;
  return (
    <section className="start" aria-labelledby="start-heading">
      <div className="row">
        <h2 id="start-heading">Getting started</h2>
        <p className="muted">{left === 0 ? "All done" : `${steps.length - left} of ${steps.length} done`}</p>
        <button type="button" className={left === 0 ? "main" : "quiet"} onClick={() => set("done")}>
          Hide this list
        </button>
      </div>
      <ol>
        {steps.map((step) => {
          const words = guide[step.id];
          return (
            <li key={step.id} className={step.done ? "done" : undefined}>
              <strong>{words.title}</strong>
              <span className="hidden">{step.done ? " (done)" : " (to do)"}</span>
              {!step.done && (
                <span>
                  {" "}
                  {words.text} <PageLink to={words.to}>{words.link}</PageLink>
                  {step.id === "server" && (
                    <>
                      {" "}
                      or <PageLink to="/linux">add a Linux server</PageLink>
                    </>
                  )}
                </span>
              )}
            </li>
          );
        })}
      </ol>
      {left === 0 && <p className="muted">Everything on this list is set up. You can hide it now.</p>}
    </section>
  );
}

/** Starts the tour again, from the Account page. */
export function TakeTheTour() {
  const { set } = useContext(TourContext);
  return (
    <section>
      <h2>Tour</h2>
      <p>A one-minute look at where everything is in IBRAMENU.</p>
      <div className="row">
        <button type="button" onClick={() => set("new")}>
          Take the tour
        </button>
      </div>
    </section>
  );
}

