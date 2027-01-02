import { useId, useLayoutEffect, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode, type RefObject } from "react";
import { CheckedForm } from "./Form";

interface QuestionProps {
  /** The question itself, shown in bold: "Reboot media?" */
  title: ReactNode;
  /** What answering yes does, on the same line as the question. */
  warning?: ReactNode;
  /**
   * More lines, tick boxes or fields, between the question and its buttons. A <Field> is checked
   * before the answer is taken, as in any form: a question that needs the password is a Question
   * with a password Field.
   */
  children?: ReactNode;
  /** The button that says yes: "Yes, reboot". */
  yes: string;
  /** Its full name for a screen reader, if several questions could be on one page: "Yes, reboot media". */
  yesName?: string;
  /** For an answer that can lose work, such as removing something. */
  danger?: boolean;
  /**
   * The person said yes. `values` holds the fields among the children.
   * While a promise is pending the button says "Working…". If it fails, its message is shown in
   * the box, which stays open. Close the box yourself once it worked.
   */
  onYes: (values: FormData) => void | Promise<void>;
  /** The person said no, or pressed Escape. */
  onCancel: () => void;
  /** The button that says no. */
  cancel?: string;
  /** What the box is, for a screen reader. Without it, the question names the box. */
  label?: string;
  /**
   * Where the keyboard goes when the box closes and the button that opened it is gone,
   * such as the heading of the card.
   */
  back?: RefObject<HTMLElement | null>;
}

/**
 * The box that asks "are you sure?" before something is changed.
 *
 * It keeps the keyboard's place: the box takes the focus when it opens, so a screen reader reads
 * the question; Escape says no; and when it closes, the focus goes back to the button that opened
 * it. Show one per card at a time, and put it near that button.
 */
export function Question({ title, warning, children, yes, yesName, danger, onYes, onCancel, cancel = "Cancel", label, back }: QuestionProps) {
  const box = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const backTo = useRef(back);
  backTo.current = back;

  // A layout effect, because its clean-up runs while the box is still on the page: only then
  // can it tell whether the focus was inside the box.
  useLayoutEffect(() => {
    const here = box.current;
    const opener = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : undefined;
    here?.focus();
    here?.scrollIntoView?.({ block: "nearest" });
    return () => {
      // If the person has already gone somewhere else, they stay there.
      const active = document.activeElement;
      if (active && active !== document.body && !here?.contains(active)) return;
      const to = opener?.isConnected ? opener : backTo.current?.current;
      to?.focus();
    };
  }, []);

  async function answer(event: FormEvent<HTMLFormElement>) {
    if (busy) return;
    setProblem("");
    try {
      const result = onYes(new FormData(event.currentTarget));
      if (!result) return;
      setBusy(true);
      await result;
    } catch (error) {
      setProblem((error as Error).message);
    }
    setBusy(false);
  }

  function keys(event: KeyboardEvent) {
    if (event.key !== "Escape" || busy) return;
    event.stopPropagation();
    onCancel();
  }

  return (
    <div
      className="confirm ask"
      role="group"
      aria-label={label}
      aria-labelledby={label ? undefined : titleId}
      tabIndex={-1}
      ref={box}
      onKeyDown={keys}
    >
      <CheckedForm onSubmit={(event) => void answer(event)}>
        <p>
          <strong id={titleId}>{title}</strong>
          {warning && <> {warning}</>}
        </p>
        {children}
        {problem && (
          <p role="alert" className="bad">
            {problem}
          </p>
        )}
        <div className="row">
          <button type="submit" className={danger ? "danger" : undefined} aria-label={busy ? undefined : yesName} aria-disabled={busy}>
            {busy ? "Working…" : yes}
          </button>
          <button type="button" aria-disabled={busy} onClick={() => !busy && onCancel()}>
            {cancel}
          </button>
        </div>
      </CheckedForm>
    </div>
  );
}
