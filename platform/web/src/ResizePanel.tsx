import { useEffect, useRef, useState } from "react";
import { getGuestSize, resizeGuest, type Guest, type GuestSize, type Job } from "./api";
import { Field, Form } from "./Form";

interface ResizeProps {
  /** The connection of the guest. */
  id: number;
  guest: Guest;
  /** True while an action runs for the guest, such as its disk growing. */
  busy: boolean;
  /** Called with the job of a change that the server accepted. */
  onSent: (job: Job) => void;
  onClose: () => void;
}

const cores = (count: number) => (count === 1 ? "1 CPU core" : `${count} CPU cores`);

/** Shows the processor, memory and disk of a guest, and lets an administrator change them. */
export function ResizePanel({ id, guest, busy, onSent, onClose }: ResizeProps) {
  const [size, setSize] = useState<GuestSize>();
  const [problem, setProblem] = useState("");
  const [typed, setTyped] = useState({ cores: "", memory: "", disk: "" });
  // What came of the last change, said once Proxmox has been read again.
  const [result, setResult] = useState<{ good: boolean; text: string }>();
  // The sizes that were asked for, until that reading.
  const asked = useRef<{ cores: number; memoryMb: number; diskGb: number } | undefined>(undefined);
  // Counts up to read the size again after a change.
  const [round, setRound] = useState(0);
  const label = guest.name ? `${guest.name} (${guest.id})` : String(guest.id);
  const field = (part: string) => `resize-${part}-${id}-${guest.id}`;
  const what = guest.kind === "vm" ? "VM" : "container";

  // Read again when a change has finished.
  useEffect(() => {
    if (busy) return;
    const controller = new AbortController();
    getGuestSize(id, guest.id, controller.signal)
      .then((answer) => {
        if (controller.signal.aborted) return;
        setSize(answer);
        setTyped({ cores: String(answer.cores), memory: String(answer.memoryMb), disk: String(answer.diskGb) });
        setProblem("");
        const wanted = asked.current;
        if (!wanted) return;
        asked.current = undefined;
        const waits = Boolean(answer.pendingCores || answer.pendingMemoryMb);
        const has = { cores: answer.pendingCores || answer.cores, memoryMb: answer.pendingMemoryMb || answer.memoryMb };
        if (has.cores !== wanted.cores || has.memoryMb !== wanted.memoryMb || (answer.disk !== "" && answer.diskGb < wanted.diskGb)) {
          setResult({ good: false, text: "Proxmox still shows the old size, so the change didn't go through. The reason is under Latest actions, further down this page." });
          return;
        }
        const now = `${cores(answer.cores)}, ${answer.memoryMb} MB of memory${answer.disk !== "" ? ` and a disk of ${answer.diskGb} GB` : ""}`;
        setResult({
          good: true,
          text: waits
            ? "Saved. It takes effect when the VM is next restarted."
            : `Done. ${label} now has ${now}.`,
        });
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, [id, guest.id, busy, round]);

  const grows = size !== undefined && size.disk !== "" && Number(typed.disk) > size.diskGb;
  const pending = size ? [size.pendingCores ? cores(size.pendingCores) : "", size.pendingMemoryMb ? `${size.pendingMemoryMb} MB memory` : ""].filter(Boolean) : [];

  async function send(values: FormData) {
    if (!size) return;
    setResult(undefined);
    const wanted = { cores: Number(typed.cores), memoryMb: Number(typed.memory), diskGb: Number(typed.disk) };
    if (wanted.cores === size.cores && wanted.memoryMb === size.memoryMb && !(wanted.diskGb > size.diskGb)) {
      throw new Error("Nothing to change: these are the sizes it has now.");
    }
    if (size.disk !== "" && wanted.diskGb < size.diskGb) throw new Error("A disk can only grow. Proxmox can't make one smaller.");
    // Only what differs is sent.
    const job = await resizeGuest(id, guest.id, {
      ...(wanted.cores !== size.cores ? { cores: wanted.cores } : {}),
      ...(wanted.memoryMb !== size.memoryMb ? { memoryMb: wanted.memoryMb } : {}),
      ...(grows ? { diskGb: wanted.diskGb, confirm: String(values.get(field("confirm"))), password: String(values.get(field("password"))) } : {}),
    });
    asked.current = wanted;
    onSent(job);
    // A change that is already over is read back now. A growing disk is read back when it ends.
    if (job.state !== "running") setRound((n) => n + 1);
  }

  // "8192" reads easier as 8 GB.
  function gigabytes(megabytes: string) {
    const amount = Number(megabytes);
    if (!Number.isFinite(amount) || amount < 1024) return "1024 MB is 1 GB.";
    return `${Number((amount / 1024).toFixed(2))} GB`;
  }

  const number = { type: "number", inputMode: "numeric" as const, min: 1, step: 1 };
  return (
    <div className="confirm" role="group" aria-label={`Resize ${label}`}>
      <div className="row">
        <strong>Resize {label}</strong>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
      {problem && <p className="bad">{problem}</p>}
      {!size && !problem && <p role="status" className="working">Loading its size from Proxmox…</p>}
      {size && pending.length > 0 && (
        <p className="notes">
          <span className="note">After the next restart: {pending.join(", ")}</span>
        </p>
      )}
      {size && busy && <p role="status" className="working">Proxmox is growing the disk…</p>}
      {result && !busy && (
        <p role="status" className={result.good ? "good" : "bad"}>
          {result.text}
        </p>
      )}
      {size && !busy && (
        <Form button="Resize" onSend={send}>
          <div className="sizes">
            <Field
              name={field("cores")}
              label="CPU cores"
              hint={size.sockets > 1 ? `This VM has ${size.sockets} sockets. Change its processor in Proxmox.` : `Node ${guest.node} has ${size.maxCores}.`}
              value={typed.cores}
              onChange={(event) => setTyped({ ...typed, cores: event.target.value })}
              disabled={size.sockets > 1}
              max={size.maxCores || undefined}
              {...number}
            />
            <Field
              name={field("memory")}
              label="Memory (MB)"
              hint={gigabytes(typed.memory)}
              value={typed.memory}
              onChange={(event) => setTyped({ ...typed, memory: event.target.value })}
              max={size.maxMemoryMb || undefined}
              {...number}
              min={64}
            />
            {size.disk !== "" && (
              <Field
                name={field("disk")}
                label="Disk (GB)"
                hint={`${size.disk}${size.diskStorage ? ` on ${size.diskStorage}` : ""}. A disk can only grow.`}
                value={typed.disk}
                onChange={(event) => setTyped({ ...typed, disk: event.target.value })}
                {...number}
                min={size.diskGb}
              />
            )}
          </div>
          <p className="muted">
            {guest.kind === "container"
              ? "A container gets its new processor and memory straight away, without a restart."
              : size.running
                ? "This VM is running, so new processor and memory take effect when it's next restarted from here or from Proxmox. A reboot from inside the VM isn't enough."
                : "This VM is stopped, so it starts with the new processor and memory."}
            {size.disk === "" && " IBRAMENU couldn't tell which disk it starts from, so grow its disk in Proxmox."}
          </p>
          {grows && (
            <>
              <div className="heads-up">
                <p>
                  <strong>Growing a disk can't be undone.</strong> Proxmox can't make a disk smaller again, so the {what} keeps
                  the {typed.disk} GB.
                </p>
                <p>
                  {guest.kind === "container"
                    ? "The disk grows straight away, and the container's file system with it."
                    : "The disk grows straight away, but the partition and file system inside the VM have to grow too. Most cloud images do that at the next boot; otherwise do it inside the VM."}
                </p>
              </div>
              <Field name={field("confirm")} label={`Name of the ${what}`} hint={`Type ${size.confirm} to confirm.`} autoComplete="off" autoCapitalize="none" spellCheck={false} />
              <Field name={field("password")} label="Your password" type="password" autoComplete="current-password" />
            </>
          )}
        </Form>
      )}
    </div>
  );
}
