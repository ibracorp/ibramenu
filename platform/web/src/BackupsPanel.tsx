import { useEffect, useState } from "react";
import { getBackups, type Action, type ActionDetails, type Backup, type Guest } from "./api";
import { Form } from "./Form";
import { formatBytes, formatTime } from "./format";

interface BackupsProps {
  /** The connection of the guest. */
  id: number;
  guest: Guest;
  /** True while an action runs for the guest. */
  busy: boolean;
  /** The names of the storage that can take a backup of the guest. */
  storage: string[];
  /** Asks for an action. The message of an error is shown to the person. */
  onOrder: (action: Action, details: ActionDetails) => Promise<void>;
  onClose: () => void;
}

/** Shows the backups of a guest, and lets the person make one now. */
export function BackupsPanel({ id, guest, busy, storage, onOrder, onClose }: BackupsProps) {
  const [backups, setBackups] = useState<Backup[]>();
  const [problem, setProblem] = useState("");
  const label = guest.name ? `${guest.name} (${guest.id})` : String(guest.id);
  const field = (part: string) => `${part}-${id}-${guest.id}`;

  // Read again when an action for the guest has finished.
  useEffect(() => {
    if (busy) return;
    const controller = new AbortController();
    getBackups(id, guest.id, controller.signal)
      .then((list) => {
        if (controller.signal.aborted) return;
        setBackups(list);
        setProblem("");
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, [id, guest.id, busy]);

  return (
    <div className="confirm" role="group" aria-label={`Backups of ${label}`}>
      <div className="row">
        <strong>Backups of {label}</strong>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
      {problem && <p className="bad">{problem}</p>}
      {!backups && !problem && <p role="status">Reading the backups…</p>}
      {backups?.length === 0 && <p className="bad">This guest has no backup.</p>}
      {backups && backups.length > 0 && (
        <div className="scroll" tabIndex={0} role="region" aria-label={`List of backups of ${label}`}>
          <table>
            <thead>
              <tr>
                {["Made", "Storage", "Size", "Notes"].map((column) => (
                  <th key={column} scope="col">
                    {column}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {backups.map((backup) => (
                <tr key={`${backup.storage} ${backup.time}`}>
                  <th scope="row">{formatTime(backup.time)}</th>
                  <td>{backup.storage}</td>
                  <td>{formatBytes(backup.size)}</td>
                  <td className="wrap">
                    {backup.notes}
                    {backup.protected && " (protected)"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {busy ? (
        <p role="status">An action is running for this guest. You can make a backup when it has finished.</p>
      ) : storage.length === 0 ? (
        <p className="muted">
          No storage that allows backups is available on the node of this guest. Add one in Proxmox under Datacenter,
          Storage.
        </p>
      ) : (
        <Form
          button="Back up now"
          onSend={(values) =>
            onOrder("backup", {
              storage: String(values.get(field("storage"))),
              mode: values.get(field("mode")) === "stop" ? "stop" : "snapshot",
            })
          }
        >
          <p>
            A backup is a full copy of the guest on the storage you choose. It can take a while and needs space there.
            IBRAMENU never removes older backups to make room.
          </p>
          <div className="field">
            <label htmlFor={field("storage")}>Storage for the backup</label>
            <select id={field("storage")} name={field("storage")}>
              {storage.map((name) => (
                <option key={name}>{name}</option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor={field("mode")}>How to back up</label>
            <select id={field("mode")} name={field("mode")} aria-describedby={field("mode-hint")}>
              <option value="snapshot">While it keeps running</option>
              <option value="stop">Stopped during the backup</option>
            </select>
            <p id={field("mode-hint")} className="muted">
              While it runs, nothing is interrupted, but programs that were writing at that moment may need to repair
              their data after a restore. Stopped gives the cleanest copy: a running guest is shut down first and
              started again when the backup is done.
            </p>
          </div>
        </Form>
      )}
    </div>
  );
}
