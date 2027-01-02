import { useEffect, useState } from "react";
import { getAuditLog, getHostJobHistory, getJobHistory, type AuditEntry, type HostJob, type Job } from "./api";
import { hostActionWords, hostStateWords } from "./HostJobs";
import { formatTime } from "./format";
import { actionWords, result } from "./InventoryView";
import { StopJob } from "./StopJob";
import { matches, TableTools, useTableTools } from "./TableTools";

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

  // One search for the whole page. It looks through the rows that have been loaded so far.
  const tools = useTableTools<"all" | "problems">("all", "activity");
  const jobWords = (job: Job) => `${actionWords[job.action]?.done ?? job.action} ${job.subject ?? ""}`;
  const hostJobWords = (job: HostJob) => `${hostActionWords[job.action] ?? job.action} ${job.subject ?? ""}`;
  const jobFailed = (job: Job) => job.state !== "ok" && job.state !== "running";
  const hostJobFailed = (job: HostJob) => job.state === "failed" || job.state === "unknown";
  const entryFailed = (entry: AuditEntry) => !/^(ok|requested)/.test(entry.result);
  const onlyProblems = tools.view === "problems";
  const shownJobs = (jobs ?? []).filter(
    (job) =>
      (!onlyProblems || jobFailed(job)) &&
      matches(tools.words, job.address?.replace("https://", ""), jobWords(job), job.guestName, job.guestId, job.user, result(job)),
  );
  const shownHostJobs = hostJobs.filter(
    (job) =>
      (!onlyProblems || hostJobFailed(job)) &&
      matches(tools.words, job.hostName, hostJobWords(job), job.user, hostStateWords[job.state] ?? job.state, job.detail),
  );
  const shownEntries = (entries ?? []).filter(
    (entry) => (!onlyProblems || entryFailed(entry)) && matches(tools.words, entry.user, entry.action, entry.target, entry.result),
  );
  const total = (jobs?.length ?? 0) + hostJobs.length + (entries?.length ?? 0);
  const problems = (jobs ?? []).filter(jobFailed).length + hostJobs.filter(hostJobFailed).length + (entries ?? []).filter(entryFailed).length;
  const more = moreJobs || moreHostJobs || moreEntries;
  const nothing = <p className="muted">Nothing here matches.</p>;

  return (
    <>
      <h1>Activity</h1>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!jobs && !problem && <p role="status" className="working">Loading…</p>}

      {jobs && total > 0 && (
        <>
          <TableTools
            label="Search by server, guest, person or action"
            words={tools.words}
            onWords={tools.setWords}
            views={[
              { name: "all", label: "All" },
              { name: "problems", label: "Problems", count: problems },
            ]}
            view={tools.view}
            onView={tools.setView}
            shown={shownJobs.length + shownHostJobs.length + shownEntries.length}
            total={total}
          />
          {tools.filtered && more && (
            <p className="muted">Only the rows loaded so far are searched. Use the "Show older" buttons to load more.</p>
          )}
        </>
      )}

      {jobs && (
        <>
          <h2>Actions</h2>
          <p className="muted">Everything IBRAMENU asked a server to do, newest first.</p>
          {jobs.length === 0 ? (
            <p>No actions yet.</p>
          ) : shownJobs.length === 0 ? (
            nothing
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
                  {shownJobs.map((job) => (
                    <tr key={job.id}>
                      <td>{formatTime(job.startedAt)}</td>
                      <td>{job.address?.replace("https://", "")}</td>
                      <td>
                        {actionWords[job.action]?.done ?? job.action}
                        {job.subject && ` ${job.subject}`}
                      </td>
                      <th scope="row">{job.guestName ? `${job.guestName} (${job.guestId})` : job.guestId || "No guest"}</th>
                      <td>{job.user}</td>
                      <td className={job.state === "ok" ? "" : job.state === "running" || job.state === "stopped" ? "wrap" : "bad wrap"}>
                        {result(job)}
                        {job.connectionId !== undefined && (
                          <StopJob id={job.connectionId} job={job} onAsked={(now) => setJobs((before) => before?.map((one) => (one.id === now.id ? now : one)))} />
                        )}
                      </td>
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
            Updates, services, agent and Docker changes. The command output is on the server's card, under Linux servers.
          </p>
          {shownHostJobs.length === 0 && nothing}
          <div className="scroll" tabIndex={0} role="region" aria-label="Changes on Linux servers" hidden={shownHostJobs.length === 0}>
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
                {shownHostJobs.map((job) => (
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
                      {job.rebootRequired && job.state === "ok" && ". The server needs a reboot."}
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
            Who did what, to which system, and the result. It also records refused requests, sign-ins, and changes to connections.
          </p>
          {entries.length > 0 && shownEntries.length === 0 && nothing}
          <div className="scroll" tabIndex={0} role="region" aria-label="Audit log" hidden={entries.length > 0 && shownEntries.length === 0}>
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
                {shownEntries.map((entry) => (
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
                Show older entries
              </button>
            </p>
          )}
        </>
      )}
    </>
  );
}
