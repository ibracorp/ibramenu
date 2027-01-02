import { useState } from "react";
import { stopProxmoxJob, stoppable } from "./api";
import type { Job } from "./api";
import { Question } from "./Question";
import { useCan } from "./Role";

/** What stopping leaves behind, so that the person knows before they answer. */
const stopWords: Partial<Record<Job["action"], { what: string; after: string }>> = {
  backup: {
    what: "backup",
    after: "Proxmox removes the unfinished backup file. If the backup had shut the guest down, Proxmox starts it again.",
  },
  restore: { what: "restore", after: "Proxmox removes the half-restored guest. The backup itself stays." },
  "download-template": { what: "download", after: "Proxmox removes the part that was downloaded." },
};

/** Says whether somebody already asked Proxmox to stop this job. It ends a moment later. */
export const stopAsked = (job: Job) => job.state === "running" && (job.detail ?? "").startsWith("Stop requested by ");

/**
 * A Stop button for a backup, a restore or a template download that is
 * running. It asks first, and shows nothing for a job that can't be stopped
 * or to someone whose role may not start such a job either.
 */
export function StopJob({ id, job, onAsked }: { id: number; job: Job; onAsked?: (job: Job) => void }) {
  const can = useCan();
  const [asking, setAsking] = useState(false);
  const words = stopWords[job.action];
  if (!words || !stoppable(job) || !(job.action === "backup" ? can.operate : can.admin)) return null;
  if (stopAsked(job)) return <span className="muted"> Stopping…</span>;

  if (!asking)
    return (
      <>
        {" "}
        <button type="button" className="quiet" aria-label={`Stop this ${words.what}`} onClick={() => setAsking(true)}>
          Stop
        </button>
      </>
    );
  return (
    <Question
      title={`Stop this ${words.what}?`}
      warning={words.after}
      yes="Yes, stop it"
      cancel="Keep going"
      onYes={async () => {
        onAsked?.(await stopProxmoxJob(id, job.id));
        setAsking(false);
      }}
      onCancel={() => setAsking(false)}
    />
  );
}
