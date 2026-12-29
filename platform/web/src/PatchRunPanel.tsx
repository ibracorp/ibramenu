import { useRef, useState } from "react";
import { useCan } from "./Role";
import {
  actOnGuest,
  getBackups,
  getJobs,
  getUpdates,
  startPatchRun,
  stopPatchRun,
  type GuestRef,
  type Host,
  type PatchRun,
  type PatchStep,
  type UpdateList,
} from "./api";
import { formatTime } from "./format";

const runWords: Record<PatchRun["state"], string> = {
  running: "In progress",
  stopping: "Stopping after the current server",
  ok: "Done, every server passed its checks",
  failed: "Stopped at a failed check",
  stopped: "Stopped manually",
};

const stepWords: Record<PatchStep["state"], string> = {
  waiting: "Waiting for its turn",
  installing: "Installing updates",
  checking: "Running health checks",
  ok: "Done",
  failed: "Failed",
  skipped: "Skipped",
};

export const patchUnderWay = (run?: PatchRun) => run?.state === "running" || run?.state === "stopping";

/** What one server answered when it was asked for its updates. */
interface Plan {
  host: Host;
  list?: UpdateList;
  problem?: string;
  /** For a server that is a Proxmox guest: when it was last backed up (0 for never), or why that is not known. */
  backup?: { newest: number; problem?: string };
}

/** A backup older than this is pointed out before a patch run. */
const freshBackup = 24 * 60 * 60;

const guestWords = (guest: GuestRef) => `${guest.kind === "vm" ? "VM" : "container"} ${guest.id}`;

/** A name that Proxmox takes for a snapshot, with the time in it: patch-20261228-1830. */
export function snapshotName(now: Date): string {
  const two = (n: number) => String(n).padStart(2, "0");
  return `patch-${now.getFullYear()}${two(now.getMonth() + 1)}${two(now.getDate())}-${two(now.getHours())}${two(now.getMinutes())}`;
}

/** Takes a snapshot of a guest and waits until Proxmox is done with it. */
async function takeSnapshot(guest: GuestRef, name: string, server: string) {
  let job = await actOnGuest(guest.connectionId, guest.id, "snapshot", {
    snapshot: name,
    description: "Taken by IBRAMENU before a patch run",
  });
  for (let waited = 0; job.state === "running" && waited < 600; waited++) {
    await new Promise((resolve) => setTimeout(resolve, 1000));
    job = (await getJobs(guest.connectionId)).find((other) => other.id === job.id) ?? job;
  }
  if (job.state !== "ok") {
    throw new Error(
      `The snapshot of ${server} ${job.state === "running" ? "is taking too long" : "failed"}${
        job.detail ? `: ${job.detail.replace(/\.?$/, ".")}` : "."
      } The patch run wasn't started.`,
    );
  }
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
  const [snapshots, setSnapshots] = useState(false);
  const [progress, setProgress] = useState("");
  const taken = useRef(new Set<number>());

  const can = useCan();
  // Only an operator or an administrator starts and stops patch runs.
  const able = can.operate ? hosts.filter((host) => host.connected && host.limits?.system === "manage") : [];
  const busy = patchUnderWay(run);
  if (able.length === 0 && !run) return null;

  async function plan() {
    setProblem("");
    setAsking(false);
    setSkipped(new Set());
    taken.current.clear();
    setPlans([]);
    const answers: Plan[] = [];
    // One server after the other, so that the answers arrive in the order of the list.
    for (const [index, host] of able.entries()) {
      setAsked(index + 1);
      const answer: Plan = { host };
      try {
        answer.list = await getUpdates(host.id);
      } catch (error) {
        answer.problem = (error as Error).message;
      }
      if (host.guest && answer.list && answer.list.updates.length > 0) {
        try {
          const backups = await getBackups(host.guest.connectionId, host.guest.id);
          answer.backup = { newest: Math.max(0, ...backups.map((backup) => backup.time)) };
        } catch (error) {
          answer.backup = { newest: 0, problem: (error as Error).message };
        }
      }
      answers.push(answer);
      setPlans([...answers]);
    }
    setAsked(0);
  }

  const chosen = (plans ?? []).filter((item) => item.list && item.list.updates.length > 0 && !skipped.has(item.host.id));

  const guests = chosen.filter((item) => item.host.guest);

  async function start() {
    setSending(true);
    setProblem("");
    try {
      if (snapshots) {
        const name = snapshotName(new Date());
        for (const { host } of guests) {
          // After a failure, a second try does not repeat the snapshots that were taken.
          if (taken.current.has(host.id)) continue;
          setProgress(`Taking a snapshot of ${host.name}…`);
          await takeSnapshot(host.guest!, name, host.name);
          taken.current.add(host.id);
        }
      }
      setProgress("");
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
      setProgress("");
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
        A patch run installs pending updates one server at a time, in the order listed. After each server it checks that the agent still responds and that no service has failed since. It stops at the first failed check and leaves the remaining servers untouched.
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
                {step.rebootRequired && step.state === "ok" && <p className="bad">This server needs a reboot to finish its updates.</p>}
              </li>
            ))}
          </ol>
          {run.state === "running" && can.operate && (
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
        <p className="muted">No connected server has system access set to manage right now.</p>
      )}
      {!busy && plans && (
        <div className="confirm">
          <h3>Servers and pending updates</h3>
          {asked > 0 && (
            <p role="status">
              Checking server {asked} of {able.length}…
            </p>
          )}
          <ol className="jobs">
            {plans.map(({ host, list, problem: why, backup }) => (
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
                      ? "no pending updates"
                      : `${list.updates.length} ${list.updates.length === 1 ? "update" : "updates"}${
                          list.updates.some((update) => update.security)
                            ? `, ${list.updates.filter((update) => update.security).length} for security`
                            : ""
                        }`)}
                </label>
                {host.guest && backup && <BackupNote guest={host.guest} backup={backup} />}
              </li>
            ))}
          </ol>
          {asked === 0 && (
            <>
              <p className="muted">
                To see or pick individual packages, open Updates on that server. Servers with read-only system access aren't listed here.
              </p>
              <div className="row">
                {chosen.length > 0 && !asking && (
                  <button type="button" onClick={() => setAsking(true)}>
                    Patch {chosen.length} {chosen.length === 1 ? "server" : "servers"}
                  </button>
                )}
                <button type="button" onClick={() => void plan()}>
                  Refresh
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
                Install the listed updates on {chosen.map((item) => item.host.name).join(", ")}, in this order? Each server installs exactly the versions it just listed. Services affected by an update may restart.
                The run stops at the first server that fails a check.
              </p>
              {guests.length > 0 && (
                <>
                  <label>
                    <input type="checkbox" checked={snapshots} disabled={sending} onChange={() => setSnapshots(!snapshots)} /> Take
                    a snapshot of {guests.map((item) => item.host.name).join(", ")} in Proxmox first
                  </label>
                  <p className="muted">
                    A patch run can't undo anything by itself. With a snapshot you can roll the guest back on the Proxmox page, and delete the snapshot there once everything looks good. If a snapshot can't be taken, the patch run doesn't start.
                  </p>
                </>
              )}
              {progress && <p role="status">{progress}</p>}
              <div className="row">
                <button type="button" aria-disabled={sending} onClick={() => !sending && void start()}>
                  Yes, start the patch run
                </button>
                <button type="button" onClick={() => setAsking(false)}>
                  Cancel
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

/** Says when the Proxmox guest behind a server was last backed up. */
function BackupNote({ guest, backup }: { guest: GuestRef; backup: NonNullable<Plan["backup"]> }) {
  const what = `Its guest in Proxmox, ${guestWords(guest)},`;
  if (backup.problem) return <p className="muted">Couldn't read the backups of {guestWords(guest)}: {backup.problem}</p>;
  if (backup.newest === 0) return <p className="bad">{what} has no backup.</p>;
  const fresh = Date.now() / 1000 - backup.newest < freshBackup;
  return (
    <p className={fresh ? "muted" : "bad"}>
      {what} was last backed up on {formatTime(backup.newest)}
      {fresh ? "." : ", more than a day ago."}
    </p>
  );
}
