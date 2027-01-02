import { useEffect, useState, type ReactNode } from "react";
import { useCan } from "./Role";
import { getBackups, getCreateOptions, type Action, type ActionDetails, type Backup, type CreateOptions, type Guest } from "./api";
import { Field, Form } from "./Form";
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
  /** True if the server has a create token, which restoring needs. */
  canRestore: boolean;
  /** Asks for a backup to be restored as a new guest. The message of an error is shown to the person. */
  onRestore: (volume: string, newId: number, storage: string) => Promise<void>;
  onClose: () => void;
  /** The line that says how the last action is going or how it ended. */
  result?: ReactNode;
}

/** Shows the backups of a guest, and lets the person make one now or restore one as a new guest. */
export function BackupsPanel({ id, guest, busy, storage, onOrder, canRestore, onRestore, onClose, result }: BackupsProps) {
  const [backups, setBackups] = useState<Backup[]>();
  const [problem, setProblem] = useState("");
  const can = useCan();
  // The backup that the person is about to restore.
  const [restoring, setRestoring] = useState<Backup>();
  // Free IDs and storage for a restored guest, read when the person asks to restore.
  const [options, setOptions] = useState<CreateOptions>();
  const [optionsProblem, setOptionsProblem] = useState("");
  const label = guest.name ? `${guest.name} (${guest.id})` : String(guest.id);
  const field = (part: string) => `${part}-${id}-${guest.id}`;

  // Refresh when an action for the guest has finished.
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

  useEffect(() => {
    if (!restoring) return;
    const controller = new AbortController();
    setOptions(undefined);
    setOptionsProblem("");
    getCreateOptions(id, controller.signal)
      .then((next) => {
        if (!controller.signal.aborted) setOptions(next);
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setOptionsProblem(error.message);
      });
    return () => controller.abort();
  }, [id, restoring]);

  // Storage on the guest's node that can hold the disks of a guest of its kind.
  const node = options?.nodes.find((candidate) => candidate.name === guest.node);
  const disks = (guest.kind === "vm" ? node?.vmStorage : node?.containerStorage) ?? [];
  const canOffer = can.admin && canRestore && !busy && backups?.some((backup) => backup.volume);

  return (
    <div className="confirm" role="group" aria-label={`Backups of ${label}`}>
      <div className="row">
        <strong>Backups of {label}</strong>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
      {problem && <p className="bad">{problem}</p>}
      {!backups && !problem && <p role="status" className="working">Loading backups…</p>}
      {backups?.length === 0 && (
        <>
          <p className="bad">IBRAMENU can't see any backups of this guest.</p>
          <p className="muted">
            If Proxmox shows some, IBRAMENU lacks permission to see them. Press "Change permissions" above, tick "Control guests", and include the storage that holds your backups.
          </p>
        </>
      )}
      {backups && backups.length > 0 && (
        <div className="scroll" tabIndex={0} role="region" aria-label={`List of backups of ${label}`}>
          <table>
            <thead>
              <tr>
                {["Made", "Storage", "Size", "Notes", ...(canOffer ? ["Actions"] : [])].map((column) => (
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
                  {canOffer && (
                    <td>
                      {backup.volume && (
                        <button
                          type="button"
                          aria-label={`Restore the backup from ${formatTime(backup.time)}`}
                          aria-expanded={restoring?.volume === backup.volume}
                          onClick={() => setRestoring(restoring?.volume === backup.volume ? undefined : backup)}
                        >
                          Restore
                        </button>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {backups && backups.length > 0 && !can.admin && (
        <p className="muted">Restoring a backup creates a new guest, which is for administrators.</p>
      )}
      {backups && backups.length > 0 && can.admin && !canRestore && (
        <p className="muted">
          To restore backups, press "Change permissions" above and tick "Create guests". A backup is restored as a new guest.
        </p>
      )}

      {!can.operate ? null : busy ? (
        <p role="status" className="working">An action is running for this guest. Backup and restore are available once it finishes.</p>
      ) : restoring && canRestore && can.admin ? (
        <Form
          key={`${restoring.volume} ${options?.nextId ?? 0}`}
          button="Restore as a new guest"
          onSend={async (values) => {
            if (!options || disks.length === 0) throw new Error("There's no storage to restore to yet.");
            await onRestore(restoring.volume, Number(values.get(field("new-id"))), String(values.get(field("disks"))));
            setRestoring(undefined);
          }}
          extra={
            <button type="button" onClick={() => setRestoring(undefined)}>
              Cancel
            </button>
          }
        >
          <p>
            <strong>
              Restore the backup of {label} from {formatTime(restoring.time)} as a new guest?
            </strong>{" "}
            {label} isn't changed and nothing is overwritten. The new guest gets its own ID and stays off until you start it.
          </p>
          <p>
            It keeps the name and settings of {guest.name || "the original"}, with new MAC addresses, except that IBRAMENU turns "Start at boot" off for the copy, so that the two don't start side by side at the node's next reboot. If it uses a static IP address, change it on one of the two before running both.
          </p>
          {optionsProblem && <p className="bad">{optionsProblem}</p>}
          {!options && !optionsProblem && <p role="status" className="working">Loading the free IDs and storage…</p>}
          {options && disks.length === 0 && (
            <p className="bad">
              No storage on {guest.node} can hold this guest's disks right now. Check the storage in Proxmox under Datacenter, Storage.
            </p>
          )}
          {options && disks.length > 0 && (
            <>
              <Field
                name={field("new-id")}
                label="ID of the new guest"
                hint={options.nextId > 0 ? `${options.nextId} is the next free ID in Proxmox.` : "An ID that no other guest uses, from 100 up."}
                type="number"
                inputMode="numeric"
                min={100}
                max={999999999}
                defaultValue={options.nextId > 0 ? options.nextId : undefined}
                autoComplete="off"
              />
              <div className="field">
                <label htmlFor={field("disks")}>Storage for the new guest's disks</label>
                <select id={field("disks")} name={field("disks")} aria-describedby={field("disks-hint")}>
                  {disks.map((place) => (
                    <option key={place.name} value={place.name}>
                      {place.name} ({formatBytes(place.free)} free)
                    </option>
                  ))}
                </select>
                <p id={field("disks-hint")} className="muted">
                  A restored guest needs as much space as its disks are large, which is usually more than the size of the backup.
                </p>
              </div>
            </>
          )}
        </Form>
      ) : storage.length === 0 ? (
        <p className="muted">
          No storage that allows backups is available on this guest's node. Add one in Proxmox under Datacenter, Storage.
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
            A full copy of the guest on the storage you choose. It can take a while and needs space there.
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
            <label htmlFor={field("mode")}>Backup mode</label>
            <select id={field("mode")} name={field("mode")} aria-describedby={field("mode-hint")}>
              <option value="snapshot">Snapshot (keeps running)</option>
              {!guest.self && <option value="stop">Stop (shut down during the backup)</option>}
            </select>
            <p id={field("mode-hint")} className="muted">
              {guest.self
                ? "IBRAMENU runs in this guest, so only Snapshot is offered: Stop would shut IBRAMENU down halfway."
                : "Snapshot doesn't interrupt the guest. Stop gives the cleanest copy: the guest is shut down for the backup and started again after."}
            </p>
          </div>
        </Form>
      )}
      {/* How the last action from this panel is going or how it ended, under the button that started it. */}
      {result}
    </div>
  );
}
