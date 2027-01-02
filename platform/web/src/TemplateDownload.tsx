import { useEffect, useRef, useState } from "react";
import { downloadTemplate, getJobs, getTemplateCatalogue, type Job, type TemplateCatalogue } from "./api";
import { copyText, selectText } from "./copyText";
import { StopJob } from "./StopJob";

const jobsEvery = 2_000; // milliseconds, while a download runs

/** What the sections of Proxmox's list are called. */
const sections: Record<string, string> = { system: "Operating systems", turnkeylinux: "TurnKey Linux apps", mail: "Mail" };

interface Props {
  /** The Proxmox server and the node that downloads. */
  id: number;
  node: string;
  /** The file names of the templates the node already has. */
  have: string[];
  /** Called with the volume of a template once it has been downloaded, such as local:vztmpl/debian-13….tar.zst. */
  onDone: (volume: string) => Promise<void> | void;
}

/**
 * Downloads a container template from Proxmox's own list to a storage of a
 * node. Proxmox does the download and checks the file; IBRAMENU only asks.
 */
export function TemplateDownload({ id, node, have, onDone }: Props) {
  const [catalogue, setCatalogue] = useState<TemplateCatalogue>();
  const [problem, setProblem] = useState("");
  const [template, setTemplate] = useState("");
  const [storage, setStorage] = useState("");
  const [job, setJob] = useState<Job>();
  const [sending, setSending] = useState(false);
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  // Counts up to read the list again.
  const [round, setRound] = useState(0);
  const commandText = useRef<HTMLPreElement>(null);
  const field = (name: string) => `template-${name}-${id}`;

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const answer = await getTemplateCatalogue(id, node, controller.signal);
        if (controller.signal.aborted) return;
        setCatalogue(answer);
        setProblem("");
        setStorage((before) => (answer.storage.includes(before) ? before : (answer.storage[0] ?? "")));
      } catch (error) {
        if (!controller.signal.aborted) setProblem((error as Error).message);
      }
    })();
    return () => controller.abort();
  }, [id, node, round]);

  // Follows the download until Proxmox says how it ended.
  const running = job?.state === "running";
  const jobId = job?.id;
  useEffect(() => {
    if (!running || jobId === undefined) return;
    const controller = new AbortController();
    const timer = setInterval(async () => {
      try {
        const now = (await getJobs(id, controller.signal)).find((one) => one.id === jobId);
        if (controller.signal.aborted || !now || now.state === "running") return;
        setJob(now);
        // "NAME to STORAGE on NODE"
        const [file, , place] = (now.subject ?? "").split(" ");
        if (now.state === "ok" && file && place) {
          setTemplate(""); // it can't be downloaded twice
          await onDone(`${place}:vztmpl/${file}`);
        }
      } catch {
        // The next look tries again.
      }
    }, jobsEvery);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
    // onDone is a new function at every render of the form.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id, running, jobId]);

  if (problem && !catalogue) {
    return (
      <div className="confirm">
        <p role="alert" className="bad">
          {problem}
        </p>
      </div>
    );
  }
  if (!catalogue) {
    return (
      <div className="confirm">
        <p role="status" className="working">Loading the templates Proxmox offers…</p>
      </div>
    );
  }

  if (!catalogue.canDownload) {
    const copy = async () => {
      if (await copyText(catalogue.command)) return setCopied("yes");
      // The browser did not allow it: mark the command, so one key press copies it.
      selectText(commandText.current);
      setCopied("no");
    };
    return (
      <div className="confirm">
        <p>
          <strong>Downloading needs one more privilege.</strong> Run this in the shell of a Proxmox node, as root, then
          press "Check again".
        </p>
        <pre className="wrap" ref={commandText}>
          {catalogue.command}
        </pre>
        <div className="row">
          <button type="button" onClick={() => void copy()}>
            {copied === "yes" ? "Copied" : "Copy command"}
          </button>
          <button type="button" onClick={() => setRound((n) => n + 1)}>
            Check again
          </button>
        </div>
        {copied === "no" && (
          <p role="alert" className="bad">
            Copy blocked by the browser. Press Ctrl+C (Cmd+C on a Mac).
          </p>
        )}
        <details className="more">
          <summary>What this command allows</summary>
          <p className="muted">
            It adds the Datastore.AllocateTemplate privilege to the role IbramenuCreate, which the setup command created.
            With it, the create token can add and remove container templates and ISO images on your storage, and nothing
            else new. If you named the role differently, use that name. To keep the privilege when you run the setup
            command again, tick "Download container templates" there.
          </p>
        </details>
      </div>
    );
  }

  if (catalogue.storage.length === 0) {
    return (
      <div className="confirm">
        <p className="bad">
          No storage on node {node} allows container templates. In Proxmox, open Datacenter, Storage, edit a storage and add
          "Container template" to its content.
        </p>
      </div>
    );
  }

  const groups = [...new Set(catalogue.templates.map((one) => one.section))];
  const chosen = catalogue.templates.find((one) => one.template === template);

  async function start() {
    if (!chosen) {
      setProblem("Choose a template to download.");
      return;
    }
    setSending(true);
    setProblem("");
    try {
      setJob(await downloadTemplate(id, node, storage, chosen.template));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setSending(false);
    }
  }

  return (
    <div className="confirm">
      <div className="field">
        <label htmlFor={field("name")}>Template to download</label>
        <select id={field("name")} value={template} disabled={running} onChange={(event) => setTemplate(event.target.value)}>
          <option value="">Choose one of {catalogue.templates.length}</option>
          {groups.map((section) => (
            <optgroup key={section} label={sections[section] ?? section}>
              {catalogue.templates
                .filter((one) => one.section === section)
                .map((one) => (
                  <option key={one.template} value={one.template} disabled={have.includes(one.template)}>
                    {one.template.replace(/_(amd64|arm64)\.tar\.\w+$/, "")}
                    {have.includes(one.template) ? " (downloaded)" : ""}
                  </option>
                ))}
            </optgroup>
          ))}
        </select>
        <p className="muted">
          {chosen ? chosen.headline : "From Proxmox's own list. Proxmox downloads the file and checks it."}
        </p>
      </div>
      {catalogue.storage.length > 1 && (
        <div className="field">
          <label htmlFor={field("storage")}>Save it on</label>
          <select id={field("storage")} value={storage} disabled={running} onChange={(event) => setStorage(event.target.value)}>
            {catalogue.storage.map((name) => (
              <option key={name}>{name}</option>
            ))}
          </select>
        </div>
      )}
      {running ? (
        <>
          <p role="status" className="working">
            Downloading to {storage} on {node}…
          </p>
          {job && (
            <div>
              <StopJob id={id} job={job} onAsked={setJob} />
            </div>
          )}
        </>
      ) : (
        <div className="row">
          <button type="button" aria-disabled={sending} onClick={() => !sending && void start()}>
            Download{catalogue.storage.length === 1 ? ` to ${storage}` : ""}
          </button>
        </div>
      )}
      {job?.state === "ok" && <p className="good">Downloaded. It's selected as the template above.</p>}
      {job && job.state !== "ok" && job.state !== "running" && (
        <p role="alert" className="bad">
          {job.state === "failed"
            ? `The download failed: ${job.detail}`
            : job.state === "stopped"
              ? (job.detail ?? "Stopped.")
              : `Proxmox didn't say how the download ended. ${job.detail ?? ""}`}
        </p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </div>
  );
}
