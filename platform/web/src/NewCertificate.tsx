import { useEffect, useState } from "react";
import type { SeenCertificate } from "./api";
import { Field } from "./Form";
import { Question } from "./Question";

interface Props {
  /** Makes the field names of this panel its own, such as "proxmox-3". */
  name: string;
  /** Where the person finds the fingerprint on the server itself. */
  where: string;
  /** Why such a server's certificate changes by itself. */
  why: string;
  read: (signal: AbortSignal) => Promise<SeenCertificate>;
  confirm: (fingerprint: string, password: string) => Promise<unknown>;
  /** Called once the new certificate is the accepted one. */
  onDone: () => Promise<void>;
}

/**
 * Lets an administrator accept the new certificate of a server that is
 * already connected, so that they don't have to remove it and add it again.
 */
export function NewCertificate({ name, where, why, read, confirm, onDone }: Props) {
  const [open, setOpen] = useState(false);
  const [seen, setSeen] = useState<SeenCertificate>();
  const [problem, setProblem] = useState("");
  const [round, setRound] = useState(0);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    void (async () => {
      try {
        const answer = await read(controller.signal);
        if (controller.signal.aborted) return;
        setSeen(answer);
        setProblem("");
      } catch (error) {
        if (!controller.signal.aborted) setProblem((error as Error).message);
      }
    })();
    return () => controller.abort();
    // read is a new function at every render of the card.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, round]);

  if (!open)
    return (
      <div className="row">
        <button type="button" className="main" onClick={() => setOpen(true)}>
          Confirm the new certificate
        </button>
      </div>
    );
  const cancel = (
    <button type="button" onClick={() => setOpen(false)}>
      Cancel
    </button>
  );
  if (!seen)
    return (
      <div className="confirm">
        {problem ? (
          <>
            <p role="alert" className="bad">
              {problem}
            </p>
            <div className="row">
              <button type="button" onClick={() => setRound((n) => n + 1)}>
                Try again
              </button>
              {cancel}
            </div>
          </>
        ) : (
          <p role="status" className="working">
            Looking at the server's certificate…
          </p>
        )}
      </div>
    );
  if (!seen.changed)
    return (
      <div className="confirm">
        <p>The server shows the certificate you confirmed again, so there's nothing to confirm. Reload the page.</p>
        <div className="row">{cancel}</div>
      </div>
    );
  const password = `certificate-password-${name}`;
  return (
    <Question
      title={seen.trusted ? "Use the server's new certificate?" : "Is this still your server?"}
      warning={
        seen.trusted
          ? "It now shows one that this system trusts by itself, such as one from Let's Encrypt, so there's no fingerprint to compare."
          : `It shows a new certificate. Compare this fingerprint with the one ${where}.`
      }
      yes="Yes, this is my server"
      onYes={async (values) => {
        try {
          await confirm(seen.fingerprint, String(values.get(password)));
        } catch (error) {
          // The certificate may have changed once more: show what the server has now.
          setRound((n) => n + 1);
          throw error;
        }
        await onDone();
      }}
      onCancel={() => setOpen(false)}
    >
      {!seen.trusted && (
        <p>
          <code className="wrap">{seen.fingerprint}</code>
        </p>
      )}
      <p className="muted">
        {why} The saved tokens are only sent to a server with this certificate, and nothing changes unless that server accepts
        them. Your other settings for this server stay as they are.
      </p>
      <Field name={password} label="Your password" type="password" autoComplete="current-password" />
    </Question>
  );
}
