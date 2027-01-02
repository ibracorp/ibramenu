import { useState } from "react";
import { answerGuestLink, forgetGuestLink, type GuestRef, type Host } from "./api";
import { useCan } from "./Role";

const named = (guest: GuestRef) => `${guest.kind === "container" ? "container" : guest.kind === "vm" ? "VM" : "guest"} ${guest.id}${guest.name ? ` (${guest.name})` : ""}`;

/**
 * Asks an administrator whether a Linux server is the Proxmox guest that it has a network address
 * of. IBRAMENU links the two by itself the first time, when nothing else claims the guest. After
 * that a server's own word is not enough: it could be a copy, or a server that someone took over.
 */
export function GuestLinkQuestion({ host, onAnswered }: { host: Host; onAnswered: () => Promise<void> | void }) {
  const can = useCan();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const question = host.guestQuestion;
  if (!question) return null;

  async function answer(guest: GuestRef, word: "yes" | "no") {
    setBusy(true);
    setProblem("");
    try {
      await answerGuestLink(host.id, guest, word);
      await onAnswered();
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="heads-up guest-question" role="group" aria-label={`Which Proxmox guest is ${host.name}?`}>
      <p>
        <strong>Which Proxmox guest is this?</strong>{" "}
        {question.was
          ? `It was linked to guest ${question.was.id}${question.was.name ? ` (${question.was.name})` : ""} and no longer has that guest's network address.`
          : "It has a network address of a guest that IBRAMENU couldn't link by itself."}{" "}
        Until {can.admin ? "you answer" : "an administrator answers"}, IBRAMENU won't start, shut down, snapshot or back up a guest for this server.
      </p>
      {question.candidates.map((guest) => (
        <p key={`${guest.connectionId}/${guest.id}`} className="row">
          <span>
            Proxmox {named(guest)} on node {guest.node}
            {guest.server && `, linked to ${guest.server} now`}
          </span>
          {can.admin && (
            <>
              <button type="button" aria-label={`Yes, ${host.name} is ${named(guest)}`} aria-disabled={busy} onClick={() => !busy && void answer(guest, "yes")}>
                Yes, that's this server
              </button>
              <button type="button" className="quiet" aria-label={`No, ${host.name} isn't ${named(guest)}`} aria-disabled={busy} onClick={() => !busy && void answer(guest, "no")}>
                No
              </button>
            </>
          )}
        </p>
      ))}
      {can.admin && question.candidates.some((guest) => guest.server) && (
        <p className="muted">Say yes only if you moved or copied the server yourself. A yes takes the guest away from the other server.</p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </div>
  );
}

/** Lets an administrator drop a server's saved guest, so that IBRAMENU looks again as for a new server. */
export function ForgetGuestLink({ host, onForgotten }: { host: Host; onForgotten: () => Promise<void> | void }) {
  const [problem, setProblem] = useState("");
  async function forget() {
    setProblem("");
    try {
      await forgetGuestLink(host.id);
      await onForgotten();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }
  return (
    <p className="muted">
      IBRAMENU remembers which Proxmox guest this server is, and asks before that changes.{" "}
      <button type="button" className="quiet" aria-label={`Forget the Proxmox guest of ${host.name}`} onClick={() => void forget()}>
        Forget it and look again
      </button>
      {problem && (
        <span role="alert" className="bad">
          {" "}
          {problem}
        </span>
      )}
    </p>
  );
}
