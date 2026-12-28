import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  getAppProgress,
  getCatalogue,
  getHostApps,
  listHosts,
  removeApp,
  type AppMode,
  type AppProgress,
  type CatalogueApp,
  type Host,
  type HostApp,
  type HostApps,
} from "./api";
import { AppChange } from "./AppChange";
import { HostJobList, useHostJobs } from "./HostJobs";
import { formatTime } from "./format";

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
      if (app.containers === 0) return { words: "Installed, and it has no containers", tone: "bad" };
      if (app.running < app.containers) return { words: `Installed, ${app.running} of ${app.containers} containers running`, tone: "bad" };
      return { words: "Installed and running", tone: "good" };
    case "failed":
      return { words: "The last install did not finish", tone: "bad" };
    case "removed":
      return { words: "Removed, its data is kept" };
    default:
      return { words: app.running > 0 ? "Installed by IBRAMENU 2, running" : "Installed by IBRAMENU 2, stopped" };
  }
}

const stepWords = { waiting: "Waiting", running: "Under way", ok: "Done", failed: "Failed", skipped: "Not done" };

/** The change that was chosen for an app. */
type Chosen = { app: CatalogueApp; mode: AppMode } | { app: CatalogueApp; mode: "remove"; deleteData: boolean };

/** The catalogue, and the apps of one Linux server. */
export function AppsPage() {
  const [catalogue, setCatalogue] = useState<CatalogueApp[]>();
  const [hosts, setHosts] = useState<Host[]>();
  const [problem, setProblem] = useState("");
  const [hostId, setHostId] = useState<number>();
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([getCatalogue(controller.signal), listHosts(controller.signal)])
      .then(([apps, servers]) => {
        if (controller.signal.aborted) return;
        setCatalogue(apps);
        setHosts(servers.hosts);
        setHostId((before) => before ?? servers.hosts.find((host) => host.connected && host.limits?.docker !== "off")?.id);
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
      <h1>Apps</h1>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!catalogue && !problem && <p role="status">Loading…</p>}
      {catalogue && usable.length === 0 && (
        <p className="empty">
          Apps are installed on a Linux server with Docker. No connected server lets IBRAMENU see its Docker yet: add one under{" "}
          <a href="/linux">Linux servers</a>. You can still browse the catalogue below.
        </p>
      )}
      {catalogue && usable.length > 0 && (
        <div className="field">
          <label htmlFor="apps-server">Server</label>
          <select id="apps-server" className="short" value={hostId ?? ""} onChange={(event) => setHostId(Number(event.target.value))}>
            {usable.map((one) => (
              <option key={one.id} value={one.id}>
                {one.name}
              </option>
            ))}
          </select>
        </div>
      )}
      {catalogue && (
        <ServerApps
          key={host?.id ?? 0}
          host={host && usable.includes(host) ? host : undefined}
          catalogue={catalogue}
          search={search}
          category={category}
          filter={
            <div className="row">
              <div className="field grow">
                <label htmlFor="apps-search">Find an app</label>
                <input id="apps-search" type="search" value={search} onChange={(event) => setSearch(event.target.value)} />
              </div>
              <div className="field">
                <label htmlFor="apps-category">Kind</label>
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
  search: string;
  category: string;
  filter: React.ReactNode;
}

function ServerApps({ host, catalogue, search, category, filter }: ServerAppsProps) {
  const [view, setView] = useState<HostApps>();
  const [problem, setProblem] = useState("");
  const [chosen, setChosen] = useState<Chosen>();
  const [progress, setProgress] = useState<AppProgress>();
  const id = host?.id ?? 0;
  const canManage = host?.limits?.docker === "manage";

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
  const choose = (app: CatalogueApp | undefined, mode: AppMode | "remove", deleteData = false) => {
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
      {host && !view && !problem && <p role="status">Asking {host.name} for its apps…</p>}
      {host && view && (
        <>
          <h2>On {host.name}</h2>
          {view.apps.length === 0 && <p className="empty">No app from the catalogue is on this server yet.</p>}
          {view.apps.length > 0 && (
            <ul className="cards">
              {view.apps.map((app) => {
                const state = appState(app);
                return (
                  <li key={app.id}>
                    <div className="row">
                      <strong>{app.name}</strong>
                      {app.address && app.state === "installed" && (
                        <a href={app.address} target="_blank" rel="noreferrer">
                          Open
                        </a>
                      )}
                      {canManage && app.state === "installed" && (
                        <button type="button" aria-label={`${app.updateReady ? "Update" : "Change"} ${app.name}`} onClick={() => choose(byId.get(app.id), "update")}>
                          {app.updateReady ? "Update" : "Change"}
                        </button>
                      )}
                      {canManage && (app.state === "failed" || app.state === "removed") && (
                        <button type="button" aria-label={`Install ${app.name} again`} onClick={() => choose(byId.get(app.id), "install")}>
                          Install again
                        </button>
                      )}
                      {canManage && app.state === "version-2" && (
                        <button type="button" aria-label={`Take over ${app.name}`} onClick={() => choose(byId.get(app.id), "adopt")}>
                          Take over
                        </button>
                      )}
                      {canManage && app.state !== "version-2" && (
                        <button type="button" className="danger" aria-label={`Remove ${app.name}`} onClick={() => choose(byId.get(app.id), "remove")}>
                          Remove
                        </button>
                      )}
                    </div>
                    <p className={state.tone}>{state.words}</p>
                    {app.detail && <p className="wrap">{app.detail}</p>}
                    <p className="muted">
                      <code className="wrap">{app.folder}</code>
                      {app.changedAt ? ` · changed ${formatTime(app.changedAt)}` : ""}
                      {app.updateReady ? " · a newer recipe is ready" : ""}
                    </p>
                  </li>
                );
              })}
            </ul>
          )}
          {!canManage && (
            <p className="muted">
              This server only lets IBRAMENU look at Docker. To install apps from here, root on that server sets <code>"docker"</code> to{" "}
              <code>"manage"</code> in <code>/etc/ibramenu-agent/policy.json</code>.
            </p>
          )}
          {view.outdated.length > 0 && (
            <p className="muted">
              The agent on {host.name} has another version of {view.outdated.length === catalogue.length ? "the catalogue" : `${view.outdated.length} recipes`}{" "}
              than this IBRAMENU. Those apps can be installed once the agent is updated.
            </p>
          )}
          {progress && progress.steps.length > 0 && (busy || progress.running) && <Progress progress={progress} name={byId.get(progress.app ?? "")?.name} />}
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
      {host && chosen && chosen.mode !== "remove" && (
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

      <h2>Catalogue</h2>
      {filter}
      {shown.length === 0 && <p className="empty">No app matches.</p>}
      <ul className="cards apps">
        {shown.map((app) => {
          const here = onServer.get(app.id);
          return (
            <li key={app.id}>
              <div className="row">
                <strong>{app.name}</strong>
                {host && canManage && !here && !view?.outdated.includes(app.id) && (
                  <button type="button" aria-label={`Install ${app.name}`} aria-disabled={busy} onClick={() => !busy && choose(app, "install")}>
                    Install
                  </button>
                )}
              </div>
              <p>{app.summary}</p>
              <p className="muted">
                {categoryWords[app.category] ?? app.category}
                {here ? " · on this server" : ""}
                {app.access.length > 0 ? " · needs special access" : ""}
                {app.untested ? " · not tested yet" : ""}
              </p>
            </li>
          );
        })}
      </ul>
    </>
  );
}

function Progress({ progress, name }: { progress: AppProgress; name?: string }) {
  return (
    <div className="confirm" role="group" aria-label="Progress">
      <h4>
        {progress.running ? "Under way" : "Last change"}: {name ?? progress.app}
      </h4>
      <ol>
        {progress.steps.map((step) => (
          <li key={step.name}>
            {step.name}:{" "}
            <span role={step.state === "running" ? "status" : undefined} className={step.state === "ok" ? "good" : step.state === "failed" ? "bad" : "muted"}>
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
        Its containers are stopped and removed. Its data and passwords stay in <code className="wrap">{folder}</code>, so installing it again
        brings it back as it was.
      </p>
      <p>
        <label>
          <input type="checkbox" checked={deleteData} onChange={(event) => setDeleteData(event.target.checked)} /> Also delete its data
        </label>
      </p>
      {deleteData && (
        <>
          <p className="bad">
            This deletes <code className="wrap">{folder}</code> and the app's Docker volumes for good. Folders that you pointed the app at, such
            as a media library, are not touched.
          </p>
          <div className="field">
            <label htmlFor="remove-password">Your password, to confirm</label>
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
          Not now
        </button>
      </div>
    </form>
  );
}
