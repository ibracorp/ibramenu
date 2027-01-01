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
          {busy ? "Working…" : button}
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
  /** What is wrong with what was typed, shown under the field. */
  problem?: string;
}

export function Field({ label, hint, problem, ...input }: FieldProps) {
  const hintId = `${input.name}-hint`;
  const problemId = `${input.name}-problem`;
  const described = [problem ? problemId : "", hint ? hintId : ""].filter(Boolean).join(" ");
  return (
    <div className="field">
      <label htmlFor={input.name}>{label}</label>
      <input id={input.name} required aria-describedby={described || undefined} aria-invalid={problem ? true : undefined} {...input} />
      {problem && (
        <p id={problemId} className="bad" role="alert">
          {problem}
        </p>
      )}
      {hint && (
        <p id={hintId} className="muted">
          {hint}
        </p>
      )}
    </div>
  );
}
