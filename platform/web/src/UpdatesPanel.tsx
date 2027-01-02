import { AllowCommand } from "./Allow";
import { useCallback, useEffect, useState } from "react";
import { useCan } from "./Role";
import { fetchPackageLists, finishInstall, getUpdates, installUpdates, type Update, type UpdateList } from "./api";
import { HostJobList, useHostJobs } from "./HostJobs";
import { formatTime } from "./format";
import { fewRows, matches, NoMatch, SortHeading, TableTools, useSort, useTableTools } from "./TableTools";

const staleAfter = 24 * 3600; // seconds after which the package lists count as old

/** The package updates that wait on one Linux server, to approve and install. */
export function UpdatesPanel({ id, name, canManage: allowed }: { id: number; name: string; canManage: boolean }) {
  // What the server allows, and what the person may do.
  const can = useCan();
  const canManage = allowed && can.operate;
  const [list, setList] = useState<UpdateList>();
  const [problem, setProblem] = useState("");
  /** The names that are left out. Everything else is installed. */
  const [skipped, setSkipped] = useState<ReadonlySet<string>>(new Set());
  const [asking, setAsking] = useState(false);
  const [sending, setSending] = useState(false);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const updates = await getUpdates(id, signal);
        if (signal?.aborted) return;
        setList(updates);
        setProblem("");
      } catch (error) {
        if (!signal?.aborted) setProblem((error as Error).message);
      }
    },
    [id],
  );
  const { jobs, problem: jobsProblem, busy, refresh, started } = useHostJobs(id, () => void load());

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal).then(() => {
      if (!controller.signal.aborted) void refresh();
    });
    return () => controller.abort();
  }, [load, refresh]);

  async function change(ask: () => ReturnType<typeof fetchPackageLists>) {
    setSending(true);
    setProblem("");
    try {
      started(await ask());
      setAsking(false);
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setSending(false);
    }
  }

  const chosen = list?.updates.filter((update) => !skipped.has(update.name)) ?? [];
  const security = list?.updates.filter((update) => update.security).length ?? 0;
  // The search and the filter only choose what is listed. What gets installed is what is ticked.
  const tools = useTableTools<"all" | "security">("all", `updates ${id}`);
  const sort = useSort<Update>(`updates ${id}`, { Package: (update) => update.name, Type: (update) => (update.security ? "Security" : "Other") });
  const listed = sort.sorted(
    list?.updates.filter(
      (update) => (tools.view === "all" || update.security) && matches(tools.words, update.name, update.current, update.new, update.security ? "Security" : ""),
    ) ?? [],
  );
  const now = Date.now() / 1000;

  function toggle(packageName: string) {
    const next = new Set(skipped);
    if (!next.delete(packageName)) next.add(packageName);
    setSkipped(next);
    setAsking(false);
  }

  return (
    <div className="confirm">
      <h3>Updates for {name}</h3>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!list && !problem && <p role="status" className="working">Loading…</p>}
      {list && (
        <>
          <p className={security > 0 ? "bad" : "muted"}>
            {list.updates.length === 0
              ? "No pending updates."
              : `${list.updates.length} ${list.updates.length === 1 ? "update is" : "updates are"} pending${
                  security > 0 ? `, ${security} of them security updates` : ""
                }.`}
          </p>
          <p className={list.listsAt && now - list.listsAt < staleAfter ? "muted" : "bad"}>
            {list.listsAt
              ? `Package lists refreshed ${formatTime(list.listsAt)}.`
              : "Package lists not refreshed yet."}
            {(!list.listsAt || now - list.listsAt >= staleAfter) && " There may be newer updates."}
          </p>
          {list.rebootRequired && (
            <p className="notes">
              <span className="note bad" title="An installed update needs a reboot to take effect.">
                Reboot needed
              </span>
            </p>
          )}
          {list.interrupted && (
            <div className="interrupted">
              <p className="bad">
                An earlier install on this server was interrupted, so nothing can be installed until it's finished. Finishing it sets up what was already unpacked. It removes nothing and brings no newer versions.
              </p>
              {canManage && (
                <button type="button" aria-disabled={busy || sending} onClick={() => !busy && !sending && void change(() => finishInstall(id))}>
                  Finish the interrupted install
                </button>
              )}
            </div>
          )}
          {list.busy && (
            <p className="bad">The package manager is busy on this server. Updates will wait for it.</p>
          )}
          {list.updates.length > fewRows && (
            <TableTools
              label="Search packages"
              words={tools.words}
              onWords={tools.setWords}
              views={
                security > 0
                  ? [
                      { name: "all", label: "All", count: list.updates.length },
                      { name: "security", label: "Security", count: security },
                    ]
                  : undefined
              }
              view={tools.view}
              onView={tools.setView}
              shown={listed.length}
              total={list.updates.length}
            />
          )}
          {list.updates.length > 0 && listed.length === 0 && (
            <NoMatch
              what="updates"
              onClear={() => {
                tools.setWords("");
                tools.setView("all");
              }}
            />
          )}
          {listed.length > 0 && (
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    {canManage && (
                      <th scope="col">
                        <span className="hidden">Install</span>
                      </th>
                    )}
                    <SortHeading sort={sort} name="Package" />
                    <th scope="col">Installed</th>
                    <th scope="col">Update</th>
                    <SortHeading sort={sort} name="Type" />
                  </tr>
                </thead>
                <tbody>
                  {listed.map((update) => (
                    <tr key={update.name}>
                      {canManage && (
                        <td>
                          <input
                            type="checkbox"
                            aria-label={`Install ${update.name}`}
                            checked={!skipped.has(update.name)}
                            onChange={() => toggle(update.name)}
                          />
                        </td>
                      )}
                      <th scope="row">{update.name}</th>
                      <td>{update.current || "New dependency"}</td>
                      <td>{update.new}</td>
                      <td className={update.security ? "bad" : undefined}>{update.security ? "Security" : ""}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!allowed && can.operate && (
            <p className="muted">
              System access is read-only on this server. To install updates from here, run <AllowCommand change="system=manage" /> on the server, as root.
            </p>
          )}
          <div className="row">
            <button type="button" onClick={() => void load()}>
              Refresh
            </button>
            {canManage && (
              <button type="button" aria-disabled={busy || sending} onClick={() => !busy && !sending && void change(() => fetchPackageLists(id))}>
                Refresh package lists
              </button>
            )}
            {canManage && chosen.length > 0 && !asking && !list.interrupted && (
              <button type="button" aria-disabled={busy || sending} onClick={() => !busy && setAsking(true)}>
                Install {chosen.length} {chosen.length === 1 ? "update" : "updates"}
              </button>
            )}
          </div>
          {asking && (
            <>
              <p>
                Install {chosen.length === 1 ? chosen.map((update) => `${update.name} ${update.new}`) : `these ${chosen.length} updates`}{" "}
                on{" "}
                {name}? The server installs exactly the versions listed here. If one is no longer available by then, nothing is installed. Services affected by an update may restart. Config files on the server are kept.
              </p>
              <div className="row">
                <button
                  type="button"
                  aria-disabled={sending}
                  onClick={() =>
                    !sending &&
                    void change(() =>
                      installUpdates(
                        id,
                        chosen.map((update) => ({ name: update.name, version: update.new })),
                      ),
                    )
                  }
                >
                  Yes, install
                </button>
                <button type="button" onClick={() => setAsking(false)}>
                  Cancel
                </button>
              </div>
            </>
          )}
        </>
      )}
      <HostJobList jobs={jobs} problem={jobsProblem} />
    </div>
  );
}
