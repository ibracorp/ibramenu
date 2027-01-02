import { useEffect, useState, type ReactNode } from "react";
import { useCan } from "./Role";
import { getSnapshots, type Action, type ActionDetails, type Guest, type Snapshot } from "./api";
import { Field, Form } from "./Form";
import { formatTime } from "./format";

interface SnapshotsProps {
  /** The connection of the guest. */
  id: number;
  guest: Guest;
  /** True while an action runs for the guest. */
  busy: boolean;
  /** Asks for an action. The message of an error is shown to the person. */
  onOrder: (action: Action, details: ActionDetails) => Promise<void>;
  onClose: () => void;
  /** The line that says how the last action is going or how it ended. */
  result?: ReactNode;
}

/** Shows the snapshots of a guest, and lets the person take, roll back to and delete one. */
export function SnapshotsPanel({ id, guest, busy, onOrder, onClose, result }: SnapshotsProps) {
  const [snapshots, setSnapshots] = useState<Snapshot[]>();
  const [problem, setProblem] = useState("");
  // Why Proxmox can't take a snapshot of this guest, when it can't.
  const [unavailable, setUnavailable] = useState("");
  // The action that the person is asked to confirm, which cannot be undone.
  const [risky, setRisky] = useState<{ action: "rollback" | "delete-snapshot"; snapshot: Snapshot }>();
  const [formNumber, setFormNumber] = useState(0);
  const can = useCan();
  const name = guest.name || String(guest.id);
  const label = guest.name ? `${guest.name} (${guest.id})` : String(guest.id);
  const field = (part: string) => `${part}-${id}-${guest.id}`;

  // Refresh when an action for the guest has finished.
  useEffect(() => {
    if (busy) return;
    const controller = new AbortController();
    getSnapshots(id, guest.id, controller.signal)
      .then((answer) => {
        if (controller.signal.aborted) return;
        setSnapshots(answer.snapshots);
        setUnavailable(answer.unavailable ?? "");
        setProblem("");
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, [id, guest.id, busy]);

  return (
    <div className="confirm" role="group" aria-label={`Snapshots of ${label}`}>
      <div className="row">
        <strong>Snapshots of {label}</strong>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
      {problem && <p className="bad">{problem}</p>}
      {unavailable && <p className="heads-up">{unavailable}</p>}
      {!snapshots && !problem && <p role="status" className="working">Loading snapshots…</p>}
      {snapshots?.length === 0 && <p className="muted">This guest has no snapshots.</p>}
      {guest.self && can.admin && snapshots && snapshots.length > 0 && (
        <p className="muted">
          IBRAMENU runs in this guest, so it can't roll it back: that would stop IBRAMENU and undo what it saved since the snapshot. Use Proxmox
          for that.
        </p>
      )}
      {snapshots && snapshots.length > 0 && (
        <div className="scroll" tabIndex={0} role="region" aria-label={`List of snapshots of ${label}`}>
          <table>
            <thead>
              <tr>
                {["Snapshot", "Taken", "Description", ...(can.admin ? ["Actions"] : [])].map((column) => (
                  <th key={column} scope="col">
                    {column}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {snapshots.map((snapshot) => (
                <tr key={snapshot.name}>
                  <th scope="row">{snapshot.name}</th>
                  <td>{snapshot.time > 0 && formatTime(snapshot.time)}</td>
                  <td className="wrap">
                    {snapshot.description}
                    {snapshot.memory && " (with memory)"}
                  </td>
                  {can.admin && (
                    <td>
                      {busy ? (
                        <span role="status" className="working">Working…</span>
                      ) : (
                        <span className="actions">
                          {!guest.self && (
                            <button
                              type="button"
                              aria-label={`Roll back to ${snapshot.name}`}
                              onClick={() => setRisky({ action: "rollback", snapshot })}
                            >
                              Roll back
                            </button>
                          )}
                          <button
                            type="button"
                            aria-label={`Delete ${snapshot.name}`}
                            onClick={() => setRisky({ action: "delete-snapshot", snapshot })}
                          >
                            Delete
                          </button>
                        </span>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {risky ? (
        <Form
          key={`${risky.action} ${risky.snapshot.name}`}
          button={risky.action === "rollback" ? `Roll back ${name}` : `Delete ${risky.snapshot.name}`}
          onSend={async (values) => {
            await onOrder(risky.action, {
              snapshot: risky.snapshot.name,
              confirm: String(values.get(field("confirm"))),
              password: String(values.get(field("password"))),
            });
            setRisky(undefined);
          }}
          extra={
            <button type="button" onClick={() => setRisky(undefined)}>
              Cancel
            </button>
          }
        >
          {risky.action === "rollback" ? (
            <p>
              <strong>
                Roll back {label} to {risky.snapshot.name}?
              </strong>{" "}
              Everything changed since the snapshot is lost for good. A running guest is stopped, and stays off unless the snapshot includes its memory.
            </p>
          ) : (
            <p>
              <strong>
                Delete the snapshot {risky.snapshot.name} of {label}?
              </strong>{" "}
              You won't be able to roll back to it afterwards. The guest itself isn't changed.
            </p>
          )}
          <Field
            name={field("confirm")}
            label="Name of the guest"
            hint={`Type ${name} to confirm.`}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            check={(value) => (value === name ? undefined : `That isn't the guest's name. Type ${name}.`)}
          />
          <Field name={field("password")} label="Your password" type="password" autoComplete="current-password" />
        </Form>
      ) : !can.operate ? null : (
        <Form
          key={formNumber}
          button="Take snapshot"
          onSend={async (values) => {
            await onOrder("snapshot", {
              snapshot: String(values.get(field("snapshot"))),
              description: String(values.get(field("description"))),
            });
            setFormNumber((n) => n + 1); // empties the form
          }}
        >
          <Field
            name={field("snapshot")}
            label="Name of the new snapshot"
            hint="Starts with a letter. Letters, digits, dashes and underscores, such as before-update. A running virtual machine's memory isn't included."
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            maxLength={40}
            check={(value) =>
              /^[A-Za-z][A-Za-z0-9_-]{1,39}$/.test(value)
                ? undefined
                : "A snapshot name must start with a letter and be 2 to 40 letters, digits, dashes and underscores."
            }
          />
          <Field name={field("description")} label="Description" required={false} autoComplete="off" maxLength={200} />
        </Form>
      )}
      {can.operate && !can.admin && snapshots && snapshots.length > 0 && (
        <p className="muted">Rolling back to a snapshot or deleting one is for administrators.</p>
      )}
      {/* How the last action from this panel is going or how it ended, under the button that started it. */}
      {result}
    </div>
  );
}
