import { useCallback, useEffect, useState } from "react";
import { fetchPackageLists, getUpdates, installUpdates, type UpdateList } from "./api";
import { HostJobList, useHostJobs } from "./HostJobs";
import { formatTime } from "./format";

const staleAfter = 24 * 3600; // seconds after which the package lists count as old

/** The package updates that wait on one Linux server, to approve and install. */
export function UpdatesPanel({ id, name, canManage }: { id: number; name: string; canManage: boolean }) {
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
      {!list && !problem && <p role="status">Asking the server…</p>}
      {list && (
        <>
          <p className={security > 0 ? "bad" : "muted"}>
            {list.updates.length === 0
              ? "No updates are waiting."
              : `${list.updates.length} ${list.updates.length === 1 ? "update is" : "updates are"} waiting${
                  security > 0 ? `, ${security} of them for security` : ""
                }.`}
          </p>
          <p className={list.listsAt && now - list.listsAt < staleAfter ? "muted" : "bad"}>
            {list.listsAt
              ? `The server last fetched its package lists on ${formatTime(list.listsAt)}.`
              : "The server has not fetched its package lists yet."}
            {(!list.listsAt || now - list.listsAt >= staleAfter) && " Newer updates may exist."}
          </p>
          {list.rebootRequired && <p className="bad">An installed update needs a restart of this server.</p>}
          {list.busy && (
            <p className="bad">Another program is using the package manager on this server right now. Updates wait for it.</p>
          )}
          {list.updates.length > 0 && (
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    {canManage && (
                      <th scope="col">
                        <span className="hidden">Install</span>
                      </th>
                    )}
                    <th scope="col">Package</th>
                    <th scope="col">Installed</th>
                    <th scope="col">Update</th>
                    <th scope="col">Kind</th>
                  </tr>
                </thead>
                <tbody>
                  {list.updates.map((update) => (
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
                      <td>{update.current || "New, needed by an update"}</td>
                      <td>{update.new}</td>
                      <td className={update.security ? "bad" : undefined}>{update.security ? "Security" : ""}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!canManage && (
            <p className="muted">
              This server only lets IBRAMENU read its system. To install updates from here, root on that server sets{" "}
              <code>"system"</code> to <code>"manage"</code> in <code>/etc/ibramenu-agent/policy.json</code>.
            </p>
          )}
          <div className="row">
            <button type="button" onClick={() => void load()}>
              Ask again
            </button>
            {canManage && (
              <button type="button" aria-disabled={busy || sending} onClick={() => !busy && !sending && void change(() => fetchPackageLists(id))}>
                Fetch package lists
              </button>
            )}
            {canManage && chosen.length > 0 && !asking && (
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
                {name}? The server installs exactly the versions listed here. If one is no longer on offer by then, it
                installs nothing. Services that an update touches may restart. Settings files on the server are kept.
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
                  Not now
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
