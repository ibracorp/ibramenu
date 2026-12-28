import { useEffect, useState } from "react";
import { getAuditLog, getHostJobHistory, getJobHistory, type AuditEntry, type HostJob, type Job } from "./api";
import { hostActionWords, hostStateWords } from "./HostJobs";
import { formatTime } from "./format";
import { actionWords, result } from "./InventoryView";

/** Shows every action on every server, and the audit log. */
export function ActivityPage() {
  const [jobs, setJobs] = useState<Job[]>();
  const [moreJobs, setMoreJobs] = useState(false);
  const [hostJobs, setHostJobs] = useState<HostJob[]>([]);
  const [moreHostJobs, setMoreHostJobs] = useState(false);
  const [entries, setEntries] = useState<AuditEntry[]>();
  const [moreEntries, setMoreEntries] = useState(false);
  const [problem, setProblem] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    Promise.all([getJobHistory(undefined, controller.signal), getAuditLog(undefined, controller.signal)])
      .then(([history, log]) => {
        if (controller.signal.aborted) return;
        setJobs(history.jobs);
        setMoreJobs(history.more);
        setHostJobs(history.hostJobs ?? []);
        setMoreHostJobs(history.moreHostJobs ?? false);
        setEntries(log.entries);
        setMoreEntries(log.more);
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, []);

  async function olderJobs() {
    try {
      const older = await getJobHistory(jobs?.at(-1)?.id);
      setJobs((shown) => [...(shown ?? []), ...older.jobs]);
      setMoreJobs(older.more);
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  async function olderHostJobs() {
    try {
      const older = await getHostJobHistory(hostJobs.at(-1)?.id ?? 0);
      setHostJobs((shown) => [...shown, ...older.jobs]);
      setMoreHostJobs(older.more);
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  async function olderEntries() {
    try {
      const older = await getAuditLog(entries?.at(-1)?.id);
      setEntries((shown) => [...(shown ?? []), ...older.entries]);
      setMoreEntries(older.more);
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <>
      <h1>Activity</h1>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!jobs && !problem && <p role="status">Loading…</p>}

      {jobs && (
        <>
          <h2>Actions</h2>
          <p className="muted">Everything IBRAMENU asked a server to do, newest first.</p>
          {jobs.length === 0 ? (
            <p>Nothing has been done yet.</p>
          ) : (
            <div className="scroll" tabIndex={0} role="region" aria-label="Actions">
              <table>
                <thead>
                  <tr>
                    {["When", "Server", "Action", "Guest", "By", "Result"].map((column) => (
                      <th key={column} scope="col">
                        {column}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {jobs.map((job) => (
                    <tr key={job.id}>
                      <td>{formatTime(job.startedAt)}</td>
                      <td>{job.address?.replace("https://", "")}</td>
                      <td>
                        {actionWords[job.action]?.done ?? job.action}
                        {job.subject && ` ${job.subject}`}
                      </td>
                      <th scope="row">{job.guestName ? `${job.guestName} (${job.guestId})` : job.guestId}</th>
                      <td>{job.user}</td>
                      <td className={job.state === "ok" || job.state === "running" ? "" : "bad wrap"}>{result(job)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {moreJobs && (
            <p>
              <button type="button" onClick={() => void olderJobs()}>
                Show older actions
              </button>
            </p>
          )}
        </>
      )}

      {jobs && hostJobs.length > 0 && (
        <>
          <h2>Linux servers and Docker</h2>
          <p className="muted">
            Every change IBRAMENU asked a Linux server for: updates, services, the agent, and Docker containers.
            What the programs printed is with the server, under Linux servers.
          </p>
          <div className="scroll" tabIndex={0} role="region" aria-label="Changes on Linux servers">
            <table>
              <thead>
                <tr>
                  {["When", "Server", "Change", "By", "Result"].map((column) => (
                    <th key={column} scope="col">
                      {column}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {hostJobs.map((job) => (
                  <tr key={job.id}>
                    <td>{formatTime(job.startedAt)}</td>
                    <th scope="row">{job.hostName}</th>
                    <td>
                      {hostActionWords[job.action] ?? job.action}
                      {job.subject && ` ${job.subject}`}
                    </td>
                    <td>{job.user}</td>
                    <td className={job.state === "failed" || job.state === "unknown" ? "bad wrap" : "wrap"}>
                      {hostStateWords[job.state] ?? job.state}
                      {job.detail && job.state !== "ok" && `: ${job.detail}`}
                      {job.rebootRequired && job.state === "ok" && ". The server needs a restart."}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {moreHostJobs && (
            <p>
              <button type="button" onClick={() => void olderHostJobs()}>
                Show older changes
              </button>
            </p>
          )}
        </>
      )}

      {entries && (
        <>
          <h2>Audit log</h2>
          <p className="muted">
            Who did what, to which system, and the result. It also has what was refused, sign-ins, and changes to
            connections.
          </p>
          <div className="scroll" tabIndex={0} role="region" aria-label="Audit log">
            <table>
              <thead>
                <tr>
                  {["When", "Who", "What", "Where", "Result"].map((column) => (
                    <th key={column} scope="col">
                      {column}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {entries.map((entry) => (
                  <tr key={entry.id}>
                    <td>{formatTime(entry.at)}</td>
                    <td>{entry.user}</td>
                    <td>{entry.action}</td>
                    <td>{entry.target.replace("https://", "")}</td>
                    <td className={/^(ok|requested)/.test(entry.result) ? "wrap" : "bad wrap"}>{entry.result}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {moreEntries && (
            <p>
              <button type="button" onClick={() => void olderEntries()}>
                Show older lines
              </button>
            </p>
          )}
        </>
      )}
    </>
  );
}
