import { useCallback, useContext, useEffect, useState } from "react";
import { getOverview, type NightRun, type Overview, type OverviewIssue, type OverviewLinux, type OverviewProxmox, type OwnBackup } from "./api";
import { formatPart, formatTime } from "./format";
import { PageLink } from "./PageLink";
import { useRemembered } from "./remember";
import { useCan } from "./Role";
import { SortHeading, useSort } from "./TableTools";
import { GettingStarted, TourContext } from "./Tour";

/** How often the page reads everything again by itself. */
const refreshEvery = 60_000;

const plural = (number: number, one: string, many: string) => `${number} ${number === 1 ? one : many}`;
const rank = { attention: 0, info: 1, ok: 2 } as const;
const byLevel = <T extends { level: keyof typeof rank; name: string }>(list: T[]) =>
  [...list].sort((a, b) => rank[a.level] - rank[b.level] || a.name.localeCompare(b.name));
const attention = (issues: OverviewIssue[]) => issues.filter((issue) => issue.level === "attention");

/** How a server is, as a short mark. */
function Mark({ server }: { server: OverviewLinux | OverviewProxmox }) {
  const issues = attention(server.issues).length;
  if ("connected" in server ? !server.connected : !server.reachable) return <span className="note bad">Offline</span>;
  if (issues > 0) return <span className="note bad">{plural(issues, "issue", "issues")}</span>;
  return <span className="note good">OK</span>;
}

const unknown = <span className="muted">–</span>;

function Updates({ server }: { server: OverviewLinux }) {
  if (server.updates === undefined) return unknown;
  if (server.updates === 0) return <span className="muted">None</span>;
  if (server.security) {
    return (
      <>
        {server.updates} <span className="note bad">{server.security} security</span>
      </>
    );
  }
  return <>{server.updates}</>;
}

/** Pending updates of Proxmox itself. "Can't see" is never shown as none. */
function NodeUpdates({ server }: { server: OverviewProxmox }) {
  const hidden = server.updateNotes.length > 0 && <span className="note">{server.updates === undefined ? "Can't see" : "Partial"}</span>;
  if (server.updates === undefined) return hidden || unknown;
  return (
    <>
      {server.updates === 0 ? <span className="muted">None</span> : server.updates}
      {hidden && <> {hidden}</>}
    </>
  );
}

function Containers({ server }: { server: OverviewLinux }) {
  if (server.containers === undefined) return unknown;
  if (server.troubled) {
    return (
      <>
        {server.containers} <span className="note bad">{server.troubled} unhealthy</span>
      </>
    );
  }
  return <>{server.containers}</>;
}

/** The home page: how everything is, pending updates and backups, at a glance. */
/** What the home page says about alerts that didn't get to a place, such as Discord during an outage. */
export function notSent({ waiting, failed }: { waiting: number; failed: number }): string {
  const sentences: string[] = [];
  if (waiting > 0) sentences.push(`${plural(waiting, "alert hasn't", "alerts haven't")} been sent yet. IBRAMENU keeps trying for a day.`);
  if (failed > 0) sentences.push(`${plural(failed, "alert", "alerts")} couldn't be sent in the last day.`);
  return sentences.join(" ");
}

/** How long ago something began, in words: "7 hours", "75 minutes". */
function sinceText(from: number, now: number): string {
  const minutes = Math.max(0, Math.floor((now - from) / 60));
  return minutes < 120 ? plural(minutes, "minute", "minutes") : `${Math.floor(minutes / 60)} hours`;
}

/** What the home page says about one run of the last day, and how it is marked. */
export function nightLine(run: NightRun, now: number): { mark: "good" | "bad" | "muted"; text: string } {
  const detail = run.detail ? ` ${run.detail}` : "";
  switch (run.state) {
    case "ok":
      return { mark: "good", text: run.detail ?? "Nothing needs attention." };
    case "attention":
      return { mark: "bad", text: run.detail ?? "Needs attention." };
    case "failed":
      return { mark: "bad", text: `Failed.${detail}` };
    case "missed":
      return { mark: "bad", text: `Missed.${detail}` };
    case "skipped":
      return { mark: "muted", text: `Skipped.${detail}` };
    case "running": {
      const where = run.detail ? ` ${run.detail}.` : "";
      if (run.slow) return { mark: "bad", text: `Still running after ${sinceText(run.at, now)}.${where} Nothing was stopped, and its next runs are skipped until it ends.` };
      return { mark: "muted", text: `In progress.${where}` };
    }
  }
}

/** What the home page says about the latest backup of IBRAMENU itself. */
export function backupLine(backup: OwnBackup): { mark: "good" | "bad"; text: string } {
  if (backup.at && !backup.ok) {
    const again = backup.retryAt
      ? ` IBRAMENU will try again at ${new Date(backup.retryAt * 1000).toLocaleTimeString(undefined, { timeStyle: "short" })}.`
      : "";
    return { mark: "bad", text: `Failed.${backup.detail ? ` ${backup.detail}` : ""}${again}` };
  }
  if (backup.overdue) {
    return { mark: "bad", text: backup.at ? "Overdue. A planned backup wasn't made, and IBRAMENU doesn't know why." : "Overdue. The first planned backup wasn't made, and IBRAMENU doesn't know why." };
  }
  return { mark: "good", text: backup.checked ? "Saved, read back and checked." : "Saved." };
}

const hasReport = (run: NightRun) => run.state === "ok" || run.state === "attention" || run.state === "failed";

/** What ran by itself in the last day: schedules, and the backup of IBRAMENU itself. */
function LastDay({ automation, now, admin }: { automation: NonNullable<Overview["automation"]>; now: number; admin: boolean }) {
  const { backup } = automation;
  const own = backup && backupLine(backup);
  return (
    <section aria-labelledby="overview-night">
      <h2 id="overview-night">Last 24 hours</h2>
      <ul className="findings panel">
        {automation.runs.map((run) => {
          const line = nightLine(run, now);
          return (
            <li key={run.runId} className={line.mark}>
              <strong>
                <PageLink to={hasReport(run) ? `/maintenance/report/${run.runId}` : "/maintenance"}>{run.name}</PageLink>
              </strong>
              <span className="muted">
                {" "}
                {run.state === "running" ? "since " : ""}
                {formatTime(run.at)}
                {run.byHand ? ", run by hand" : ""}:
              </span>{" "}
              {line.text}
            </li>
          );
        })}
        {backup && own && (
          <li className={own.mark}>
            <strong>{admin ? <PageLink to="/backup">Backup of IBRAMENU</PageLink> : "Backup of IBRAMENU"}</strong>
            {backup.at ? <span className="muted"> {formatTime(backup.at)}:</span> : ":"} {own.text}
          </li>
        )}
      </ul>
      {automation.more ? (
        <p className="muted">
          {plural(automation.more, "more schedule", "more schedules")} ran. <PageLink to="/maintenance">See all results</PageLink>
        </p>
      ) : null}
    </section>
  );
}

export function OverviewPage() {
  const can = useCan();
  // While the list of what is left to set up is on the page, it is what says where to start.
  const guided = useContext(TourContext).state === "guide" && can.admin;
  const [overview, setOverview] = useState<Overview>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  // The filter, the search and the sorting are kept while the person looks at other pages.
  const [onlyTroubled, setOnlyTroubled] = useRemembered<boolean>("troubled home", false);
  const [words, setWords] = useRemembered<string>("words home", "");
  // Until a heading is pressed, servers that need attention come first.
  const sort = useSort<OverviewLinux>("home", {
    Server: (server) => server.name,
    Status: (server) => (!server.connected ? 0 : rank[server.level] + 1),
    "Pending updates": (server) => server.updates,
    Disk: (server) => server.disk,
    "Failed services": (server) => server.failedServices,
    Containers: (server) => server.containers,
  });

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const answer = await getOverview(signal);
      if (signal?.aborted) return;
      setOverview(answer);
      setProblem("");
    } catch (error) {
      if (!signal?.aborted) setProblem((error as Error).message);
    }
  }, []);

  // Reads again every minute, but not while nobody is looking at the page.
  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    const timer = window.setInterval(() => {
      if (document.visibilityState !== "hidden") void load(controller.signal);
    }, refreshEvery);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [load]);

  async function refresh() {
    setBusy(true);
    await load();
    setBusy(false);
  }

  if (!overview) {
    return (
      <>
        <h1>Home</h1>
        {problem ? (
          <p role="alert" className="bad">
            {problem}
          </p>
        ) : (
          <p role="status" className="working">Checking your servers…</p>
        )}
      </>
    );
  }

  const linux = byLevel(overview.linux);
  const proxmox = byLevel(overview.proxmox);
  const servers = [...proxmox, ...linux];
  if (servers.length === 0) {
    return (
      <>
        <h1>Home</h1>
        <div className="confirm">
          <p>
            <strong>Welcome to IBRAMENU.</strong> Nothing is connected yet. Once it is, this page shows server health, pending updates and backups at a glance.
          </p>
          {guided ? null : can.admin ? (
            <p>
              Start by <PageLink to="/proxmox">connecting a Proxmox server</PageLink> or{" "}
              <PageLink to="/linux">adding a Linux server</PageLink>.
            </p>
          ) : (
            <p>An administrator can connect a Proxmox server or add a Linux server.</p>
          )}
        </div>
        <GettingStarted />
      </>
    );
  }

  const troubled = servers.filter((server) => server.level === "attention");
  const online = overview.linux.filter((server) => server.connected).length + overview.proxmox.filter((server) => server.reachable).length;
  const counted = overview.linux.filter((server) => server.updates !== undefined);
  const nodeUpdates = overview.proxmox.filter((server) => server.updates !== undefined);
  const updates = [...counted, ...nodeUpdates].reduce((sum, server) => sum + (server.updates ?? 0), 0);
  const hiddenUpdates = overview.proxmox.flatMap((server) => server.updateNotes.map((note) => ({ server, note })));
  const security = counted.reduce((sum, server) => sum + (server.security ?? 0), 0);
  const withBackups = overview.proxmox.filter((server) => server.reachable && server.backupsKnown);
  const unprotected = withBackups.reduce((sum, server) => sum + server.unprotected, 0);
  const failedBackups = overview.proxmox.reduce((sum, server) => sum + server.failedBackups, 0);

  const wanted = words.trim().toLowerCase();
  const shownLinux = sort.sorted(
    linux.filter((server) => (!onlyTroubled || server.level === "attention") && (!wanted || server.name.toLowerCase().includes(wanted))),
  );
  const troubledLinux = linux.filter((server) => server.level === "attention").length;
  const check = overview.lastCheck;

  return (
    <div className="overview">
      <div className="row">
        <h1>Home</h1>
        <p className="muted">Updated {new Date(overview.at * 1000).toLocaleTimeString(undefined, { timeStyle: "short" })}</p>
        <button type="button" disabled={busy} onClick={() => void refresh()}>
          {busy ? "Refreshing…" : "Refresh"}
        </button>
      </div>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}

      <GettingStarted />

      {overview.interrupted && <Interrupted last={overview.interrupted} />}

      {overview.guestQuestions && (
        <p className="agents-notice">
          <span className="note bad">Proxmox guest</span> {overview.guestQuestions.slice(0, 3).join(", ")}
          {overview.guestQuestions.length > 3 && ` and ${overview.guestQuestions.length - 3} more`}{" "}
          {overview.guestQuestions.length === 1 ? "has" : "have"} a network address of a guest that IBRAMENU didn't link{" "}
          {overview.guestQuestions.length === 1 ? "it" : "them"} to. Nothing is done to a guest for{" "}
          {overview.guestQuestions.length === 1 ? "that server" : "those servers"} until an administrator confirms it.{" "}
          <PageLink to="/linux">{can.admin ? "Answer on Linux servers" : "See Linux servers"}</PageLink>
        </p>
      )}

      {overview.agents && (
        <p className="agents-notice">
          <span className="note">Agents</span> {plural(overview.agents.outdated, "agent is", "agents are")} out of date: {overview.agents.version}{" "}
          is available.{" "}
          {!can.admin ? (
            <span className="muted">An administrator can update them.</span>
          ) : (
            <PageLink to="/linux">{overview.agents.ready > 0 ? "Update all agents" : "See what to do"}</PageLink>
          )}
        </p>
      )}

      {overview.alerts && (
        <p className="agents-notice">
          <span className="note">Alerts</span> {notSent(overview.alerts)}{" "}
          {can.admin ? <PageLink to="/alerts">See why</PageLink> : <span className="muted">An administrator can see why.</span>}
        </p>
      )}

      <dl className="tiles">
        <div>
          <dt>Need attention</dt>
          <dd className={troubled.length > 0 ? "bad" : "good"}>
            {troubled.length} <small>of {plural(servers.length, "server", "servers")}</small>
          </dd>
        </div>
        <div>
          <dt>Online</dt>
          <dd className={online < servers.length ? "bad" : undefined}>
            {online} <small>of {servers.length}</small>
          </dd>
        </div>
        {(overview.linux.length > 0 || nodeUpdates.length > 0) && (
          <div>
            <dt>Pending updates</dt>
            <dd>
              {updates} {security > 0 && <small className="bad">{security} security</small>}
            </dd>
          </div>
        )}
        {overview.proxmox.length > 0 && (
          <>
            <div>
              <dt>Guests without a backup job</dt>
              <dd className={unprotected > 0 ? "bad" : undefined}>{withBackups.length > 0 ? unprotected : "–"}</dd>
            </div>
            <div>
              <dt>Failed backups</dt>
              <dd className={failedBackups > 0 ? "bad" : undefined}>{failedBackups}</dd>
            </div>
          </>
        )}
      </dl>

      <section aria-labelledby="overview-attention">
        <h2 id="overview-attention">Needs attention</h2>
        {troubled.length === 0 ? (
          <p className="good">Everything looks good. No server needs attention right now.</p>
        ) : (
          <ul className="findings panel">
            {troubled.flatMap((server) =>
              attention(server.issues).map((issue) => (
                <li key={`${"connected" in server ? "linux" : "proxmox"} ${server.id} ${issue.text}`} className="bad">
                  <strong>
                    <PageLink to={`${"connected" in server ? "/linux" : "/proxmox"}/${server.id}`}>{server.name}</PageLink>:
                  </strong>{" "}
                  {issue.text}
                  {issue.fix === "reboot" && "connected" in server && (
                    <>
                      {" "}
                      <PageLink to={`/linux/${server.id}/reboot`} label={`Reboot ${server.name}`}>
                        Reboot
                      </PageLink>
                    </>
                  )}
                </li>
              )),
            )}
          </ul>
        )}
        {check && !overview.automation?.runs.some((run) => run.runId === check.runId) && (
          <p className="muted">
            Last scheduled check: {check.name}, {formatTime(check.finishedAt)}.{" "}
            {check.attention > 0 ? `It found ${plural(check.attention, "thing", "things")} that need attention.` : "It found nothing that needs attention."}{" "}
            <PageLink to={`/maintenance/report/${check.runId}`}>View report</PageLink>
          </p>
        )}
      </section>

      {overview.automation && <LastDay automation={overview.automation} now={overview.at} admin={can.admin} />}

      {proxmox.length > 0 && (
        <section aria-labelledby="overview-proxmox">
          <h2 id="overview-proxmox">Proxmox and backups</h2>
          <div className="scroll">
            <table>
              <thead>
                <tr>
                  <th scope="col">Server</th>
                  <th scope="col">Status</th>
                  <th scope="col">Nodes online</th>
                  <th scope="col">Guests running</th>
                  <th scope="col">Updates</th>
                  <th scope="col">Backup jobs</th>
                  <th scope="col">Next backup</th>
                  <th scope="col">Last backup</th>
                  <th scope="col">Without a backup job</th>
                  <th scope="col">Failed backups</th>
                </tr>
              </thead>
              <tbody>
                {proxmox.map((server) => (
                  <tr key={server.id}>
                    <th scope="row">
                      <PageLink to={`/proxmox/${server.id}`}>{server.name}</PageLink>
                    </th>
                    <td>
                      <Mark server={server} />
                    </td>
                    {server.reachable ? (
                      <>
                        <td>
                          <span className={server.nodesOnline < server.nodes ? "bad" : undefined}>
                            {server.nodesOnline} of {server.nodes}
                          </span>
                        </td>
                        <td>
                          {server.guestsRunning} of {server.guests}
                        </td>
                        <td>
                          <NodeUpdates server={server} />
                        </td>
                        <td>{server.backupsKnown ? server.backupJobs || <span className="bad">None</span> : unknown}</td>
                        <td>{server.nextBackup ? formatTime(server.nextBackup) : unknown}</td>
                        <td>{server.lastBackup ? formatTime(server.lastBackup) : unknown}</td>
                        <td>
                          {!server.backupsKnown ? (
                            unknown
                          ) : server.unprotected > 0 ? (
                            <span className="note bad">{plural(server.unprotected, "guest", "guests")}</span>
                          ) : (
                            <span className="muted">None</span>
                          )}
                        </td>
                        <td>{server.failedBackups > 0 ? <span className="note bad">{server.failedBackups}</span> : <span className="muted">None</span>}</td>
                      </>
                    ) : (
                      <td colSpan={8}>
                        <span className="muted">Nothing could be read.</span>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {hiddenUpdates.map(({ server, note }) => (
            <p key={`${server.id} ${note}`} className="muted">
              {proxmox.length > 1 && <strong>{server.name}: </strong>}
              {note}
            </p>
          ))}
        </section>
      )}

      {linux.length > 0 && (
        <section aria-labelledby="overview-linux">
          <h2 id="overview-linux">Linux servers</h2>
          <div className="row tools">
            <div className="views" role="group" aria-label="Show">
              <button type="button" aria-pressed={!onlyTroubled} onClick={() => setOnlyTroubled(false)}>
                All ({linux.length})
              </button>
              <button type="button" aria-pressed={onlyTroubled} onClick={() => setOnlyTroubled(true)}>
                Needs attention ({troubledLinux})
              </button>
            </div>
            <input
              type="search"
              className="grow"
              aria-label="Find a server"
              placeholder="Find a server"
              value={words}
              onChange={(event) => setWords(event.target.value)}
            />
          </div>
          {shownLinux.length === 0 ? (
            <p className="empty">{wanted ? "No server matches that name." : "No Linux server needs attention."}</p>
          ) : (
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    <SortHeading sort={sort} name="Server" />
                    <SortHeading sort={sort} name="Status" />
                    <SortHeading sort={sort} name="Pending updates" />
                    <SortHeading sort={sort} name="Disk" />
                    <th scope="col">Reboot</th>
                    <SortHeading sort={sort} name="Failed services" />
                    <SortHeading sort={sort} name="Containers" />
                  </tr>
                </thead>
                <tbody>
                  {shownLinux.map((server) => (
                    <tr key={server.id}>
                      <th scope="row">
                        <PageLink to={`/linux/${server.id}`}>{server.name}</PageLink>
                        {server.os && <div className="muted os">{server.os}</div>}
                      </th>
                      <td>
                        <Mark server={server} />
                      </td>
                      {server.connected ? (
                        <>
                          <td>
                            <Updates server={server} />
                          </td>
                          <td>
                            {server.disk === undefined ? (
                              unknown
                            ) : (
                              <span className={server.disk >= 0.9 ? "bad" : undefined}>{formatPart(server.disk)}</span>
                            )}
                          </td>
                          <td>{server.rebootRequired ? <span className="note bad">Needed</span> : <span className="muted">No</span>}</td>
                          <td>
                            {server.failedServices === undefined ? (
                              unknown
                            ) : server.failedServices > 0 ? (
                              <span className="note bad">{server.failedServices}</span>
                            ) : (
                              <span className="muted">None</span>
                            )}
                          </td>
                          <td>
                            <Containers server={server} />
                          </td>
                        </>
                      ) : (
                        <td colSpan={5}>
                          <span className="muted">{server.lastSeen ? `Last connected ${formatTime(server.lastSeen)}.` : "Never connected."}</span>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      )}
    </div>
  );
}

/** How long IBRAMENU was off, in words: "3 days and 11 hours". */
function offFor(seconds: number): string {
  const minutes = Math.round(seconds / 60);
  const parts: [number, string][] = [
    [Math.floor(minutes / 1440), "day"],
    [Math.floor(minutes / 60) % 24, "hour"],
    [minutes % 60, "minute"],
  ];
  const first = parts.findIndex(([count]) => count > 0);
  if (first < 0) return "a moment";
  return parts
    .slice(first, first + 2)
    .filter(([count]) => count > 0)
    .map(([count, unit]) => `${count} ${unit}${count === 1 ? "" : "s"}`)
    .join(" and ");
}

/** What the last start ended instead of carrying on with it late. */
function Interrupted({ last }: { last: NonNullable<Overview["interrupted"]> }) {
  const shown = last.ended.slice(0, 4);
  const more = last.ended.length - shown.length;
  return (
    <p className="heads-up" role="note">
      {last.restored
        ? `A backup of IBRAMENU was restored on ${formatTime(last.at)}. What was still under way when the backup was made was ended, and nothing more was done: `
        : `IBRAMENU was off for ${last.from ? offFor(last.at - last.from) : "a while"} until ${formatTime(last.at)}. It ended what was running then instead of carrying on late: `}
      {shown.join(", ")}
      {more > 0 && ` and ${more} more`}. Check those servers before you run it again. <PageLink to="/activity">See the audit log</PageLink>
    </p>
  );
}
