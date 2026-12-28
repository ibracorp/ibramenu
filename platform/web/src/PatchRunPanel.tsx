import { useState } from "react";
import { getUpdates, startPatchRun, stopPatchRun, type Host, type PatchRun, type PatchStep, type UpdateList } from "./api";
import { formatTime } from "./format";

const runWords: Record<PatchRun["state"], string> = {
  running: "Under way",
  stopping: "Stopping after the server that is being patched",
  ok: "Done, every server passed its checks",
  failed: "Stopped at a failed check",
  stopped: "Stopped by a person",
};

const stepWords: Record<PatchStep["state"], string> = {
  waiting: "Waiting for its turn",
  installing: "Installing updates",
  checking: "Checking its health",
  ok: "Done",
  failed: "Failed",
  skipped: "Not touched",
};

export const patchUnderWay = (run?: PatchRun) => run?.state === "running" || run?.state === "stopping";

/** What one server answered when it was asked for its updates. */
interface Plan {
  host: Host;
  list?: UpdateList;
  problem?: string;
}

/**
 * Patches several Linux servers in a row. Each server is checked after its
 * updates, and the run stops at the first one that fails.
 */
export function PatchRunPanel({ hosts, run, onChanged }: { hosts: Host[]; run?: PatchRun; onChanged: () => Promise<void> }) {
  const [plans, setPlans] = useState<Plan[]>();
  const [asked, setAsked] = useState(0);
  const [skipped, setSkipped] = useState<ReadonlySet<number>>(new Set());
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const [sending, setSending] = useState(false);

  const able = hosts.filter((host) => host.connected && host.limits?.system === "manage");
  const busy = patchUnderWay(run);
  if (able.length === 0 && !run) return null;

  async function plan() {
    setProblem("");
    setAsking(false);
    setSkipped(new Set());
    setPlans([]);
    const answers: Plan[] = [];
    // One server after the other, so that the answers arrive in the order of the list.
    for (const [index, host] of able.entries()) {
      setAsked(index + 1);
      try {
        answers.push({ host, list: await getUpdates(host.id) });
      } catch (error) {
        answers.push({ host, problem: (error as Error).message });
      }
      setPlans([...answers]);
    }
    setAsked(0);
  }

  const chosen = (plans ?? []).filter((item) => item.list && item.list.updates.length > 0 && !skipped.has(item.host.id));

  async function start() {
    setSending(true);
    setProblem("");
    try {
      await startPatchRun(
        chosen.map((item) => ({
          hostId: item.host.id,
          packages: (item.list?.updates ?? []).map((update) => ({ name: update.name, version: update.new })),
        })),
      );
      setPlans(undefined);
      setAsking(false);
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setSending(false);
    }
  }

  async function stop(id: number) {
    setProblem("");
    try {
      await stopPatchRun(id);
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  function toggle(id: number) {
    const next = new Set(skipped);
    if (!next.delete(id)) next.add(id);
    setSkipped(next);
    setAsking(false);
  }

  return (
    <section aria-labelledby="patch-run-heading">
      <h2 id="patch-run-heading">Patch several servers</h2>
      <p className="muted">
        A patch run installs the waiting updates on one server after the other, in the order of the list. After each
        server it checks that the agent still answers and that no service has failed since. At the first failed check
        it stops, and the servers after it are not touched.
      </p>
      {run && (
        <div className="confirm">
          <h3>
            Patch run of {formatTime(run.startedAt)}, started by {run.user}
          </h3>
          <p role={busy ? "status" : undefined} className={run.state === "ok" ? "good" : busy ? undefined : "bad"}>
            {runWords[run.state] ?? run.state}
          </p>
          {run.detail && <p className="wrap">{run.detail}</p>}
          <ol className="jobs">
            {run.steps.map((step) => (
              <li key={step.hostId}>
                <p>
                  <strong>{step.hostName}</strong>
                  {": "}
                  <span className={step.state === "ok" ? "good" : step.state === "failed" ? "bad" : undefined}>
                    {stepWords[step.state] ?? step.state}
                  </span>
                  <span className="muted">
                    {" "}
                    · {step.packages} {step.packages === 1 ? "update" : "updates"}
                  </span>
                </p>
                {step.detail && <p className="wrap">{step.detail}</p>}
                {step.rebootRequired && step.state === "ok" && <p className="bad">This server needs a restart to finish its updates.</p>}
              </li>
            ))}
          </ol>
          {run.state === "running" && (
            <div className="row">
              <button type="button" onClick={() => void stop(run.id)}>
                Stop after this server
              </button>
            </div>
          )}
        </div>
      )}
      {!busy && able.length > 0 && !plans && (
        <div className="row">
          <button type="button" onClick={() => void plan()}>
            Plan a patch run
          </button>
        </div>
      )}
      {!busy && able.length === 0 && (
        <p className="muted">No connected server allows IBRAMENU to manage its system at the moment.</p>
      )}
      {!busy && plans && (
        <div className="confirm">
          <h3>Servers and their waiting updates</h3>
          {asked > 0 && (
            <p role="status">
              Asking server {asked} of {able.length}…
            </p>
          )}
          <ol className="jobs">
            {plans.map(({ host, list, problem: why }) => (
              <li key={host.id}>
                <label>
                  <input
                    type="checkbox"
                    aria-label={`Patch ${host.name}`}
                    checked={!!list && list.updates.length > 0 && !skipped.has(host.id)}
                    disabled={!list || list.updates.length === 0}
                    onChange={() => toggle(host.id)}
                  />{" "}
                  <strong>{host.name}</strong>
                  {": "}
                  {why && <span className="bad">{why}</span>}
                  {list &&
                    (list.updates.length === 0
                      ? "no updates are waiting"
                      : `${list.updates.length} ${list.updates.length === 1 ? "update" : "updates"}${
                          list.updates.some((update) => update.security)
                            ? `, ${list.updates.filter((update) => update.security).length} for security`
                            : ""
                        }`)}
                </label>
              </li>
            ))}
          </ol>
          {asked === 0 && (
            <>
              <p className="muted">
                To see or choose single packages, open Updates on that server. Servers whose system is read-only are
                not listed here.
              </p>
              <div className="row">
                {chosen.length > 0 && !asking && (
                  <button type="button" onClick={() => setAsking(true)}>
                    Patch {chosen.length} {chosen.length === 1 ? "server" : "servers"}
                  </button>
                )}
                <button type="button" onClick={() => void plan()}>
                  Ask again
                </button>
                <button type="button" onClick={() => setPlans(undefined)}>
                  Close
                </button>
              </div>
            </>
          )}
          {asking && (
            <>
              <p>
                Install the listed updates on {chosen.map((item) => item.host.name).join(", ")}, in this order? Each
                server installs exactly the versions it listed just now. Services that an update touches may restart.
                The run stops at the first server that fails a check.
              </p>
              <div className="row">
                <button type="button" aria-disabled={sending} onClick={() => !sending && void start()}>
                  Yes, start the patch run
                </button>
                <button type="button" onClick={() => setAsking(false)}>
                  Not now
                </button>
              </div>
            </>
          )}
        </div>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </section>
  );
}
