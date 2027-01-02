import { useCallback, useEffect, useRef, useState } from "react";
import { getHostJobs, type HostJob } from "./api";
import { formatTime } from "./format";

const checkEvery = 2_000; // milliseconds, while a change is under way

export const hostActionWords: Record<HostJob["action"], string> = {
  "install-updates": "Install updates",
  "refresh-lists": "Refresh package lists",
  "finish-install": "Finish the interrupted install",
  "restart-service": "Restart",
  "update-agent": "Update agent",
  reboot: "Reboot",
  shutdown: "Shut down",
  "docker-start": "Start container",
  "docker-stop": "Stop container",
  "docker-restart": "Restart container",
  "docker-project-start": "Start project",
  "docker-project-stop": "Stop project",
  "docker-project-restart": "Restart project",
  "docker-project-update": "Update images in",
  "docker-images-remove": "Remove",
  "app-install": "Install",
  "app-update": "Update",
  "app-adopt": "Take over",
  "app-remove": "Remove",
  "app-remove-data": "Remove and delete data of",
  "app-undo": "Undo update of",
  "app-point-remove": "Delete restore point of",
};

export const hostStateWords: Record<HostJob["state"], string> = {
  queued: "Waiting for the server",
  running: "In progress",
  ok: "Done",
  failed: "Failed",
  unknown: "Outcome unknown",
};

export const underWay = (job: HostJob) => job.state === "queued" || job.state === "running";

/**
 * Follows the changes that were asked of one Linux server. While one is
 * under way it asks again every two seconds, and calls onDone when it ended.
 */
export function useHostJobs(id: number, onDone: () => void) {
  const [jobs, setJobs] = useState<HostJob[]>();
  const [problem, setProblem] = useState("");
  const done = useRef(onDone);
  done.current = onDone;

  const refresh = useCallback(async () => {
    try {
      setJobs(await getHostJobs(id));
      setProblem("");
    } catch (error) {
      setProblem((error as Error).message);
    }
  }, [id]);

  /** Shows a change that was just asked for, before the list is read again. */
  const started = useCallback((job: HostJob) => {
    setJobs((before) => [job, ...(before ?? []).filter((other) => other.id !== job.id)]);
  }, []);

  const busy = jobs?.some(underWay) ?? false;
  const wasBusy = useRef(false);
  useEffect(() => {
    if (wasBusy.current && !busy) done.current();
    wasBusy.current = busy;
    if (!busy) return;
    const timer = setInterval(() => void refresh(), checkEvery);
    return () => clearInterval(timer);
  }, [busy, refresh]);

  return { jobs, problem, busy, refresh, started };
}

/** The latest changes on one Linux server, newest first. */
export function HostJobList({ jobs, problem }: { jobs?: HostJob[]; problem: string }) {
  if (!problem && (!jobs || jobs.length === 0)) return null;
  return (
    <>
      <h4>Latest changes</h4>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      <ul className="jobs">
        {jobs?.map((job) => (
          <li key={job.id}>
            <p>
              <strong>
                {hostActionWords[job.action] ?? job.action}
                {job.subject ? ` ${job.subject}` : ""}
              </strong>
              {": "}
              <span
                role={underWay(job) ? "status" : undefined}
                className={job.state === "ok" ? "good" : job.state === "failed" || job.state === "unknown" ? "bad" : "working"}
              >
                {hostStateWords[job.state] ?? job.state}
              </span>
              <span className="muted">
                {" "}
                · {job.user}, {formatTime(job.startedAt)}
              </span>
            </p>
            {job.detail && <p className="wrap">{job.detail}</p>}
            {job.rebootRequired && job.state === "ok" && (
              <p className="notes">
                <span className="note bad">Reboot needed</span>
              </p>
            )}
            {job.output && (
              <details>
                <summary>Output</summary>
                <pre className="log" tabIndex={0}>
                  {job.output}
                </pre>
              </details>
            )}
          </li>
        ))}
      </ul>
    </>
  );
}
