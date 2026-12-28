import { useState, type FormEvent, type InputHTMLAttributes, type ReactNode } from "react";

interface FormProps {
  button: string;
  /** Sends the form. The message of an error is shown to the person. */
  onSend: (values: FormData) => Promise<void>;
  children: ReactNode;
  /** Shown beside the button, such as a way to cancel. */
  extra?: ReactNode;
}

export function Form({ button, onSend, children, extra }: FormProps) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");

  async function send(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const values = new FormData(event.currentTarget);
    setBusy(true);
    setProblem("");
    try {
      await onSend(values);
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={(event) => void send(event)}>
      {children}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      <div className="row">
        <button type="submit" className="main" aria-disabled={busy}>
          {busy ? "One moment…" : button}
        </button>
        {extra}
      </div>
    </form>
  );
}

interface FieldProps extends InputHTMLAttributes<HTMLInputElement> {
  name: string;
  label: string;
  hint?: ReactNode;
}

export function Field({ label, hint, ...input }: FieldProps) {
  const hintId = `${input.name}-hint`;
  return (
    <div className="field">
      <label htmlFor={input.name}>{label}</label>
      <input id={input.name} required aria-describedby={hint ? hintId : undefined} {...input} />
      {hint && (
        <p id={hintId} className="muted">
          {hint}
        </p>
      )}
    </div>
  );
}
