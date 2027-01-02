import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { PageHead } from "./PageHead";
import { useRemembered } from "./remember";
import { useCan } from "./Role";
import {
  getAppProgress,
  getCatalogueAndBundles,
  getHostApps,
  getHostAppSet,
  listHosts,
  removeApp,
  removeAppPoint,
  startAppSet,
  stopAppSet,
  undoApp,
  type AppMode,
  type AppPoint,
  type AppProgress,
  type AppSet,
  type Bundle,
  type CatalogueApp,
  type Host,
  type HostApp,
  type HostApps,
  planApp,
} from "./api";
import { AppChange } from "./AppChange";
import { AppPicker, memoryWords, whyNotInSet } from "./AppPicker";
import { ReachNote } from "./Reach";
import { HostJobList, useHostJobs } from "./HostJobs";
import { formatBytes, formatTime } from "./format";

const categoryWords: Record<string, string> = {
  media: "Media",
  downloads: "Downloads",
  networking: "Networking",
  security: "Security",
  monitoring: "Monitoring",
  productivity: "Productivity",
  databases: "Databases",
  development: "Development",
  "home-automation": "Home automation",
  infrastructure: "Infrastructure",
  games: "Games",
  other: "Other",
};

/** Says what state an app is in on a server, in words. */
export function appState(app: HostApp): { words: string; tone?: "good" | "bad" } {
  switch (app.state) {
    case "installed":
      if (app.containers === 0) return { words: "Installed, but it has no containers", tone: "bad" };
      if (app.running < app.containers) return { words: `Installed, ${app.running} of ${app.containers} containers running`, tone: "bad" };
      return { words: "Installed and running", tone: "good" };
    case "failed":
      return { words: "The last install didn't finish", tone: "bad" };
    case "removed":
      return { words: "Removed, data kept" };
    default:
      return { words: app.running > 0 ? "Installed by IBRAMENU 2, running" : "Installed by IBRAMENU 2, stopped" };
  }
}

const stepWords = { waiting: "Waiting", running: "In progress", ok: "Done", failed: "Failed", skipped: "Skipped" };

/** The change that was chosen for an app. */
type Chosen = { app: CatalogueApp; mode: AppMode } | { app: CatalogueApp; mode: "remove"; deleteData: boolean } | { app: CatalogueApp; mode: "undo" };

/** Says what a restore point holds, such as "linuxserver/sonarr:4.0.19, saved 28 Dec 2026, 18:01, with a copy of the data (1.2 GB)". */
export function pointWords(point: AppPoint): string {
  const version = (point.images ?? []).join(", ") || "The earlier version";
  const why = point.reason === "undo" ? "saved before an undo on" : "saved before the update on";
  return `${version}, ${why} ${formatTime(point.createdAt)}, ${point.data ? "with a copy of the data" : "without the data"} (${point.bytes < 2 ** 20 ? "less than 1 MiB" : formatBytes(point.bytes)})`;
}

/** The requests people made for new apps, with the most wanted first. */
export const appRequests =
  "https://github.com/ibracorp/ibramenu/issues?q=" + encodeURIComponent('is:issue is:open label:"app request" sort:reactions-+1-desc');

/** The form on GitHub that asks for a new app, with what the person searched for as the app's name. */
export function requestAppAddress(search: string): string {
  const name = search.trim();
  return "https://github.com/ibracorp/ibramenu/issues/new?template=4-app-request.yml" + (name ? "&title=" + encodeURIComponent(`[App] ${name}`) : "");
}

/** The catalogue, and the apps of one Linux server. */
export function AppsPage() {
  const [catalogue, setCatalogue] = useState<CatalogueApp[]>();
  const [bundles, setBundles] = useState<Bundle[]>([]);
  const [hosts, setHosts] = useState<Host[]>();
  const [problem, setProblem] = useState("");
  // The server, the search and the category are kept while the person looks at other pages.
  const [keptHost, keepHost] = useRemembered<number>("server apps", 0);
  const [hostId, setHostId] = useState<number | undefined>(keptHost || undefined);
  const [search, setSearch] = useRemembered<string>("words apps", "");
  const [category, setCategory] = useRemembered<string>("category apps", "");

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([getCatalogueAndBundles(controller.signal), listHosts(controller.signal)])
      .then(([known, servers]) => {
        if (controller.signal.aborted) return;
        setCatalogue(known.apps);
        setBundles(known.bundles);
        setHosts(servers.hosts);
        // The server that was chosen before, if it can still take apps. Otherwise the first that can.
        const usable = servers.hosts.filter((host) => host.connected && host.limits?.docker !== "off");
        setHostId((before) => (usable.some((host) => host.id === before) ? before : usable[0]?.id));
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, []);

  const host = hosts?.find((one) => one.id === hostId);
  const usable = (hosts ?? []).filter((one) => one.connected && one.limits && one.limits.docker !== "off");

  return (
    <>
      <PageHead
        title="Apps"
        extra={
          catalogue &&
          usable.length > 0 && (
            <div className="field beside-label">
              <label htmlFor="apps-server">Server</label>
              <select
                id="apps-server"
                className="short"
                value={hostId ?? ""}
                onChange={(event) => {
                  setHostId(Number(event.target.value));
                  keepHost(Number(event.target.value));
                }}
              >
                {usable.map((one) => (
                  <option key={one.id} value={one.id}>
                    {one.name}
                  </option>
                ))}
              </select>
            </div>
          )
        }
      />
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!catalogue && !problem && <p role="status" className="working">Loading…</p>}
      {catalogue && usable.length === 0 && (
        <p className="empty">
          Apps are installed on a Linux server with Docker. No connected server gives IBRAMENU access to Docker yet: add one under{" "}
          <a href="/linux">Linux servers</a>. You can still browse the catalogue below.
        </p>
      )}
      {catalogue && (
        <ServerApps
          key={host?.id ?? 0}
          host={host && usable.includes(host) ? host : undefined}
          catalogue={catalogue}
          bundles={bundles}
          search={search}
          category={category}
          filter={
            <div className="row">
              <div className="field grow">
                <label htmlFor="apps-search">Search apps</label>
                <input id="apps-search" type="search" value={search} onChange={(event) => setSearch(event.target.value)} />
              </div>
              <div className="field">
                <label htmlFor="apps-category">Category</label>
                <select id="apps-category" value={category} onChange={(event) => setCategory(event.target.value)}>
                  <option value="">All</option>
                  {[...new Set(catalogue.map((app) => app.category))].sort().map((one) => (
                    <option key={one} value={one}>
                      {categoryWords[one] ?? one}
                    </option>
                  ))}
                </select>
              </div>
            </div>
          }
        />
      )}
    </>
  );
}

interface ServerAppsProps {
  host?: Host;
  catalogue: CatalogueApp[];
  bundles: Bundle[];
  search: string;
  category: string;
  filter: React.ReactNode;
}

function ServerApps({ host, catalogue, bundles, search, category, filter }: ServerAppsProps) {
  const [view, setView] = useState<HostApps>();
  const [problem, setProblem] = useState("");
  const [chosen, setChosen] = useState<Chosen>();
  const [progress, setProgress] = useState<AppProgress>();
  // Installing several apps in one go: the ones ticked, and how the newest set is doing.
  const [picking, setPicking] = useState(false);
  const [picked, setPicked] = useState<string[]>([]);
  const [set, setSet] = useState<AppSet>();
  const [installProblem, setInstallProblem] = useState("");
  const [starting, setStarting] = useState(false);
  const id = host?.id ?? 0;
  const can = useCan();
  // What the server allows, and what the person may do.
  const allowed = host?.limits?.docker === "manage";
  const canManage = allowed && can.operate;

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!id) return;
      try {
        const answer = await getHostApps(id, signal);
        if (signal?.aborted) return;
        setView(answer);
        setProblem("");
      } catch (error) {
        if (!signal?.aborted) setProblem((error as Error).message);
      }
    },
    [id],
  );
  const { jobs, problem: jobsProblem, busy, refresh, started } = useHostJobs(id, () => void load());

  useEffect(() => {
    if (!id) return;
    const controller = new AbortController();
    void load(controller.signal).then(() => {
      if (!controller.signal.aborted) void refresh();
    });
    return () => controller.abort();
  }, [id, load, refresh]);

  const loadSet = useCallback(async () => {
    if (!id) return;
    try {
      setSet(await getHostAppSet(id));
    } catch {
      // The list of apps says what is wrong with the server.
    }
  }, [id]);
  useEffect(() => void loadSet(), [loadSet]);
  const setRunning = set?.state === "running" || set?.state === "stopping";
  // While a set is installed, its apps come one after the other.
  useEffect(() => {
    if (!setRunning) return;
    const timer = setInterval(() => {
      void loadSet();
      void refresh();
    }, 2_000);
    return () => {
      clearInterval(timer);
      void load();
    };
  }, [setRunning, loadSet, refresh, load]);

  // While a change is under way, the server says how far it has come.
  useEffect(() => {
    if (!busy || !id) return;
    let stopped = false;
    const ask = () =>
      getAppProgress(id)
        .then((answer) => !stopped && setProgress(answer))
        .catch(() => undefined);
    void ask();
    const timer = setInterval(() => void ask(), 2_000);
    return () => {
      stopped = true;
      clearInterval(timer);
      // Once more, for how it ended.
      void getAppProgress(id)
        .then(setProgress)
        .catch(() => undefined);
    };
  }, [busy, id]);

  const onServer = new Map((view?.apps ?? []).map((app) => [app.id, app]));
  const words = search.trim().toLowerCase();
  const shown = catalogue.filter(
    (app) => (!category || app.category === category) && (!words || `${app.name} ${app.summary} ${app.category}`.toLowerCase().includes(words)),
  );
  const byId = new Map(catalogue.map((app) => [app.id, app]));
  const blocked = (app: CatalogueApp) =>
    onServer.has(app.id) ? "on this server" : view?.outdated.includes(app.id) ? "needs newer agent" : whyNotInSet(app, view?.access ?? []);
  const chosenApps = catalogue.filter((app) => picked.includes(app.id) && !blocked(app));

  // The server's own address, to say who will be able to reach the apps of a set. The server
  // reports it with the check of an app, so the first app ticked is checked once. Nothing
  // changes on the server, and without an answer the form says that it can't tell.
  const [reach, setReach] = useState<{ host: number; address?: string }>();
  const askedReach = useRef(0);
  const firstPicked = chosenApps[0]?.id;
  useEffect(() => {
    if (!picking || !id || !firstPicked || askedReach.current === id) return;
    askedReach.current = id;
    void planApp(id, firstPicked, "install", {})
      .then((plan) => plan.values.find((value) => value.name === "HOST_ADDRESS" && value.from === "default")?.value)
      .catch(() => undefined)
      .then((address) => setReach({ host: id, address }));
  }, [picking, id, firstPicked]);

  async function installSet(event: FormEvent) {
    event.preventDefault();
    if (starting || chosenApps.length === 0) return;
    setStarting(true);
    setInstallProblem("");
    try {
      setSet(await startAppSet(id, chosenApps.map((app) => ({ id: app.id, recipe: app.recipe }))));
      setProgress(undefined);
      setPicking(false);
      setPicked([]);
    } catch (error) {
      setInstallProblem((error as Error).message);
    } finally {
      setStarting(false);
    }
  }

  const choose = (app: CatalogueApp | undefined, mode: AppMode | "remove" | "undo", deleteData = false) => {
    if (!app) return;
    setChosen(mode === "remove" ? { app, mode, deleteData } : { app, mode });
  };

  return (
    <>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {host && !view && !problem && <p role="status" className="working">Loading apps from {host.name}…</p>}
      {host && view && (
        <>
          <h2>On {host.name}</h2>
          {view.apps.length === 0 && <p className="empty">No catalogue apps are installed on this server yet.</p>}
          {view.apps.length > 0 && (
            <ul className="cards apps">
              {view.apps.map((app) => {
                const state = appState(app);
                const steps = app.state === "installed" ? byId.get(app.id)?.firstRun : undefined;
                return (
                  <li key={app.id}>
                    <div className="row">
                      <strong>{app.name}</strong>
                    </div>
                    <p className={state.tone}>{state.words}</p>
                    {app.detail && <p className="wrap">{app.detail}</p>}
                    <p className="muted">
                      <code className="wrap">{app.folder}</code>
                      {app.changedAt ? ` · changed ${formatTime(app.changedAt)}` : ""}
                      {app.local ? " · only on this server" : app.bind ? ` · only on ${app.bind}` : ""}
                      {app.updateReady ? " · update available" : ""}
                      {app.updateWaits ? " · update available once the agent is updated" : ""}
                      {(app.points ?? []).length > 0 ? ` · ${app.points?.length === 1 ? "1 restore point" : `${app.points?.length} restore points`}` : ""}
                    </p>
                    {steps && (
                      <details className="more" open={(app.changedAt ?? 0) * 1000 > Date.now() - 24 * 3600 * 1000 || undefined}>
                        <summary>First steps</summary>
                        <p className="wrap">{steps}</p>
                      </details>
                    )}
                    <div className="row foot">
                      {app.address && app.state === "installed" && (
                        <a href={app.address} target="_blank" rel="noreferrer">
                          Open
                        </a>
                      )}
                      {canManage && app.state === "installed" && (can.admin || app.updateReady) && (
                        <button type="button" aria-label={`${app.updateReady ? "Update" : "Change"} ${app.name}`} onClick={() => choose(byId.get(app.id), "update")}>
                          {app.updateReady ? "Update" : "Change"}
                        </button>
                      )}
                      {canManage && (app.state === "installed" || app.state === "failed") && (app.points ?? []).length > 0 && (
                        <button type="button" aria-label={`Undo update of ${app.name}`} onClick={() => choose(byId.get(app.id), "undo")}>
                          Undo update
                        </button>
                      )}
                      {canManage && can.admin && (app.state === "failed" || app.state === "removed") && (
                        <button type="button" aria-label={`Install ${app.name} again`} onClick={() => choose(byId.get(app.id), "install")}>
                          Install again
                        </button>
                      )}
                      {canManage && can.admin && app.state === "version-2" && (
                        <button type="button" aria-label={`Take over ${app.name}`} onClick={() => choose(byId.get(app.id), "adopt")}>
                          Take over
                        </button>
                      )}
                      {canManage && can.admin && app.state !== "version-2" && (
                        <button type="button" className="danger" aria-label={`Remove ${app.name}`} onClick={() => choose(byId.get(app.id), "remove")}>
                          Remove
                        </button>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
          {!allowed && can.admin && (
            <p className="muted">
              Docker is read-only on this server. To install apps from here, set <code>"docker"</code> to <code>"manage"</code> in <code>/etc/ibramenu-agent/policy.json</code> on the server.
            </p>
          )}
          {view.outdated.length > 0 && (
            <p className="muted">
              The agent on {host.name} has a different version of {view.outdated.length === catalogue.length ? "the catalogue" : `${view.outdated.length} recipes`}{" "}
              than this IBRAMENU. Update the agent on the Linux servers page, then those apps can be installed and updated.
            </p>
          )}
          {progress && progress.steps.length > 0 && (busy || progress.running) && <Progress progress={progress} name={byId.get(progress.app ?? "")?.name} />}
          {set && (setRunning || (set.finishedAt ?? 0) * 1000 > Date.now() - 24 * 3600 * 1000) && (
            <SetPanel
              set={set}
              canStop={Boolean(canManage && can.admin)}
              onStop={async () => {
                await stopAppSet(id, set.id);
                await loadSet();
              }}
              onAgain={
                canManage && can.admin
                  ? () => {
                      setPicked(set.items.filter((item) => item.state !== "ok" && !onServer.has(item.app)).map((item) => item.app));
                      setPicking(true);
                    }
                  : undefined
              }
            />
          )}
          <HostJobList jobs={jobs} problem={jobsProblem} />
        </>
      )}
      {host && chosen && chosen.mode === "remove" && (
        <RemoveApp
          hostId={host.id}
          hostName={host.name}
          app={chosen.app}
          folder={onServer.get(chosen.app.id)?.folder ?? ""}
          onClose={() => setChosen(undefined)}
          onStarted={(job) => {
            started(job);
            setChosen(undefined);
          }}
        />
      )}
      {host && chosen && chosen.mode === "undo" && (
        <UndoApp
          hostId={host.id}
          hostName={host.name}
          app={chosen.app}
          points={onServer.get(chosen.app.id)?.points ?? []}
          onClose={() => setChosen(undefined)}
          onStarted={(job) => {
            started(job);
            setProgress(undefined);
            setChosen(undefined);
          }}
        />
      )}
      {host && chosen && chosen.mode !== "remove" && chosen.mode !== "undo" && (
        <AppChange
          hostId={host.id}
          hostName={host.name}
          app={chosen.app}
          mode={chosen.mode}
          current={onServer.get(chosen.app.id)}
          allowed={view?.access ?? []}
          onClose={() => setChosen(undefined)}
          onStarted={(job) => {
            started(job);
            setProgress(undefined);
            setChosen(undefined);
          }}
        />
      )}

      <div className="row section-head">
        <h2>Catalogue</h2>
        <a href={requestAppAddress(search)} target="_blank" rel="noreferrer">
          Request an app
        </a>
        {host && view && canManage && can.admin && (
          <button type="button" aria-expanded={picking} aria-disabled={setRunning} onClick={() => !setRunning && setPicking(!picking)}>
            Install several apps
          </button>
        )}
      </div>
      {host && picking && (
        <form className="confirm ask" aria-label="Install several apps" onSubmit={(event) => void installSet(event)}>
          <h3>Install several apps on {host.name}</h3>
          <p>
            Pick a bundle or tick the apps you want. They're installed one after the other with their default settings, which you can change afterwards. If one fails, the
            others still go ahead. An app that needs settings from you, or access this server doesn't allow, is installed on its own below.
          </p>
          <AppPicker name="set" catalogue={catalogue} bundles={bundles} chosen={picked} onChange={setPicked} blocked={blocked} />
          {chosenApps.length > 0 && memoryWords(chosenApps) && (
            <p className="muted">
              Together these apps recommend about {memoryWords(chosenApps)} of memory
              {host.facts?.memoryTotal ? `. ${host.name} has ${formatBytes(host.facts.memoryTotal)}` : ""}.
            </p>
          )}
          {chosenApps.length > 0 && reach?.host === id && <ReachNote address={reach.address} hostName={host.name} apps={chosenApps} />}
          {installProblem && (
            <p role="alert" className="bad">
              {installProblem}
            </p>
          )}
          <div className="row">
            <button type="submit" className="main" aria-disabled={starting || chosenApps.length === 0}>
              {starting ? "Working…" : chosenApps.length === 1 ? "Install 1 app" : `Install ${chosenApps.length} apps`}
            </button>
            <button type="button" onClick={() => setPicking(false)}>
              Cancel
            </button>
          </div>
        </form>
      )}
      {filter}
      {shown.length === 0 && (
        <p className="empty">
          No apps match. Is one missing?{" "}
          <a href={requestAppAddress(search)} target="_blank" rel="noreferrer">
            Request it on GitHub
          </a>
          , or{" "}
          <a href={appRequests} target="_blank" rel="noreferrer">
            vote for an app others asked for
          </a>
          .
        </p>
      )}
      <ul className="cards apps">
        {shown.map((app) => {
          const here = onServer.get(app.id);
          return (
            <li key={app.id}>
              <div className="row">
                <strong>{app.name}</strong>
                {host && canManage && can.admin && !here && !view?.outdated.includes(app.id) && (
                  <button type="button" aria-label={`Install ${app.name}`} aria-disabled={busy || setRunning} onClick={() => !busy && !setRunning && choose(app, "install")}>
                    Install
                  </button>
                )}
              </div>
              <p>{app.summary}</p>
              <p className="muted">
                {categoryWords[app.category] ?? app.category}
                {here ? " · on this server" : ""}
                {app.access.length > 0 ? " · needs extra access" : ""}
                {app.untested ? " · not tested yet" : ""}
              </p>
            </li>
          );
        })}
      </ul>
    </>
  );
}

const setHeadings: Record<AppSet["state"], string> = {
  running: "Installing",
  stopping: "Stopping after this app",
  ok: "Apps installed",
  partly: "Some apps weren't installed",
  failed: "No app was installed",
  stopped: "Install stopped",
};

const itemWords: Record<AppSet["items"][number]["state"], string> = {
  waiting: "Waiting",
  installing: "Installing",
  ok: "Installed",
  failed: "Not installed",
  skipped: "Skipped",
};

/** The apps of a set, each with how it went. */
export function SetItems({ set }: { set: AppSet }) {
  return (
    <ul className="jobs">
      {set.items.map((item) => (
        <li key={item.app}>
          <p>
            <strong>{item.name}</strong>
            {": "}
            <span
              role={item.state === "installing" ? "status" : undefined}
              className={item.state === "ok" ? "good" : item.state === "failed" ? "bad" : item.state === "installing" ? "muted working" : "muted"}
            >
              {itemWords[item.state]}
            </span>
          </p>
          {item.detail && <p className={item.state === "failed" ? "wrap" : "wrap muted"}>{item.detail}</p>}
          {item.state === "ok" && item.firstRun && <p className="wrap">{item.firstRun}</p>}
        </li>
      ))}
    </ul>
  );
}

interface SetPanelProps {
  set: AppSet;
  canStop: boolean;
  onStop: () => Promise<void>;
  /** Opens the picker with the apps that weren't installed. Left out for someone who may not install. */
  onAgain?: () => void;
}

/** How several apps that were installed in one go are doing, app by app. */
export function SetPanel({ set, canStop, onStop, onAgain }: SetPanelProps) {
  const [problem, setProblem] = useState("");
  const running = set.state === "running" || set.state === "stopping";
  const done = set.items.filter((item) => item.state !== "waiting" && item.state !== "installing").length;
  const installed = set.items.filter((item) => item.state === "ok").length;

  return (
    <div className="confirm" role="group" aria-label="Apps installed together">
      <h4>
        {setHeadings[set.state]}
        {running ? `: ${done} of ${set.items.length} apps done` : ""}
      </h4>
      {!running && set.detail && <p className={set.state === "ok" ? "good" : "bad"}>{set.detail}</p>}
      <SetItems set={set} />
      {!running && installed > 0 && (
        <p>Open each new app now and set up its first account, before someone else on your network does.</p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      <div className="row">
        {set.state === "running" && canStop && (
          <button type="button" onClick={() => void onStop().catch((error: Error) => setProblem(error.message))}>
            Stop after this app
          </button>
        )}
        {!running && installed < set.items.length && onAgain && (
          <button type="button" onClick={onAgain}>
            Choose the missing apps again
          </button>
        )}
      </div>
    </div>
  );
}

function Progress({ progress, name }: { progress: AppProgress; name?: string }) {
  return (
    <div className="confirm" role="group" aria-label="Progress">
      <h4>
        {progress.running ? "In progress" : "Last change"}: {name ?? progress.app}
      </h4>
      <ol>
        {progress.steps.map((step) => (
          <li key={step.name}>
            {step.name}:{" "}
            <span
              role={step.state === "running" ? "status" : undefined}
              className={step.state === "ok" ? "good" : step.state === "failed" ? "bad" : step.state === "running" ? "muted working" : "muted"}
            >
              {stepWords[step.state]}
            </span>
            {step.output && (step.state === "running" || step.state === "failed") && (
              <pre className="log" tabIndex={0}>
                {step.output.split("\n").slice(-12).join("\n")}
              </pre>
            )}
          </li>
        ))}
      </ol>
    </div>
  );
}

interface RemoveProps {
  hostId: number;
  hostName: string;
  app: CatalogueApp;
  folder: string;
  onStarted: (job: Parameters<ReturnType<typeof useHostJobs>["started"]>[0]) => void;
  onClose: () => void;
}

/** Asks before an app is removed, and separately before its data is deleted. */
function RemoveApp({ hostId, hostName, app, folder, onStarted, onClose }: RemoveProps) {
  const [deleteData, setDeleteData] = useState(false);
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);

  async function remove(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      onStarted(await removeApp(hostId, app.id, deleteData, deleteData ? password : undefined));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="confirm ask" aria-label={`Remove ${app.name}`} onSubmit={(event) => void remove(event)}>
      <h3>
        Remove {app.name} from {hostName}?
      </h3>
      <p>
        Its containers are removed. Data and passwords stay in <code className="wrap">{folder}</code>, so installing it again brings it back as it was.
      </p>
      <p>
        <label>
          <input type="checkbox" checked={deleteData} onChange={(event) => setDeleteData(event.target.checked)} /> Also delete its data
        </label>
      </p>
      {deleteData && (
        <>
          <p className="bad">
            This deletes <code className="wrap">{folder}</code>, the app's Docker volumes and its restore points permanently. Folders you pointed the app at, such as a media library, aren't touched.
          </p>
          <div className="field">
            <label htmlFor="remove-password">Confirm with your password</label>
            <input id="remove-password" type="password" className="short" autoComplete="current-password" required value={password} onChange={(event) => setPassword(event.target.value)} />
          </div>
        </>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      <div className="row">
        <button type="submit" className="danger" aria-disabled={busy}>
          {deleteData ? `Remove ${app.name} and delete its data` : `Remove ${app.name}, keep its data`}
        </button>
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
    </form>
  );
}

interface UndoProps {
  hostId: number;
  hostName: string;
  app: CatalogueApp;
  points: AppPoint[];
  onStarted: RemoveProps["onStarted"];
  onClose: () => void;
}

/** Asks before an app is put back to a restore point, and lets old restore points be deleted. */
function UndoApp({ hostId, hostName, app, points, onStarted, onClose }: UndoProps) {
  const [pointId, setPointId] = useState(points[0]?.id ?? "");
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const can = useCan();
  // The list is read again now and then, and a restore point can be gone by then.
  const point = points.find((one) => one.id === pointId) ?? points[0];

  async function run(event: FormEvent, what: "undo" | "delete") {
    event.preventDefault();
    if (busy || !point) return;
    setBusy(true);
    setProblem("");
    try {
      onStarted(await (what === "undo" ? undoApp(hostId, app.id, point.id, password) : removeAppPoint(hostId, app.id, point.id, password)));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="confirm ask" aria-label={`Undo update of ${app.name}`} onSubmit={(event) => void run(event, "undo")}>
      <h3>
        Undo the update of {app.name} on {hostName}?
      </h3>
      {!point && <p>This app has no restore points any more.</p>}
      {point && (
        <>
          <p>
            {app.name} goes back to a restore point: the version and settings it had then{point.data ? ", and its data as it was then" : ""}. The app is stopped while that
            happens, then started again.
          </p>
          <fieldset>
            <legend>Go back to</legend>
            {points.map((one) => (
              <label className="choice" key={one.id}>
                <input type="radio" name="restore-point" checked={one.id === point.id} onChange={() => setPointId(one.id)} /> <span className="wrap">{pointWords(one)}</span>
              </label>
            ))}
          </fieldset>
          {point.data ? (
            <p className="bad">
              Everything {app.name} has saved since then is replaced by the copy. What it has now is saved as a new restore point first, so you can undo this too. Folders
              you pointed the app at, such as a media library, aren't touched.
            </p>
          ) : (
            <p className="bad">
              This restore point has no copy of the data, so the data stays as it is now. If the newer version has changed it, the older version may not start with it.
            </p>
          )}
          <div className="field">
            <label htmlFor="undo-password">Confirm with your password</label>
            <input id="undo-password" type="password" className="short" autoComplete="current-password" required value={password} onChange={(event) => setPassword(event.target.value)} />
          </div>
        </>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      <div className="row">
        {point && (
          <button type="submit" className="main" aria-disabled={busy}>
            {busy ? "Working…" : `Undo the update of ${app.name}`}
          </button>
        )}
        {point && can.admin && (
          <button type="button" className="danger" aria-disabled={busy} onClick={(event) => (password ? void run(event, "delete") : setProblem("Enter your password to delete a restore point."))}>
            Delete this restore point
          </button>
        )}
        <button type="button" onClick={onClose}>
          Cancel
        </button>
      </div>
      <p className="muted">The two newest restore points of each app are kept on {hostName}, readable only by root. Deleting one frees its space and doesn't touch the app.</p>
    </form>
  );
}
