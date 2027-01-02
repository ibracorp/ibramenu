import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type FormHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
} from "react";

/**
 * Field checks, the same way on every form.
 *
 * A field says what is wrong with it under itself, in IBRAMENU's own words: once the person has
 * left it, and for every field once the button was pressed. The browser's own bubbles are off.
 * A form that is sent with something wrong in it isn't sent: the first such field gets the focus.
 *
 * Use <Form> for a form with one button, or <CheckedForm> where a plain <form> stood. Every
 * <Field> inside takes part by itself: `required` (on unless `required={false}`), `minLength`,
 * `type="number"` with `min` and `max`, `type="email"`, `type="url"`, and `check` for a rule
 * of its own, such as a name's pattern or two passwords that must match.
 */

/** Asks one field whether it is fine. If not, the field shows its message and gives itself back. */
type Ask = () => HTMLElement | null;

interface Checks {
  /** Counts up when anything in the form is typed, so that a field which depends on another looks again. */
  typed: number;
  /** True once the button was pressed: every field now says what is wrong with it. */
  pressed: boolean;
  join: (ask: Ask) => () => void;
}

const ChecksContext = createContext<Checks | undefined>(undefined);

interface CheckedFormProps extends Omit<FormHTMLAttributes<HTMLFormElement>, "onSubmit" | "noValidate"> {
  /** Called only when every field is fine. The browser's own sending is already prevented. */
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}

/** A <form> whose fields are checked before it is sent. */
export function CheckedForm({ onSubmit, onChange, children, ...rest }: CheckedFormProps) {
  const asks = useRef(new Set<Ask>());
  const [typed, setTyped] = useState(0);
  const [pressed, setPressed] = useState(false);
  const join = useCallback((ask: Ask) => {
    asks.current.add(ask);
    return () => void asks.current.delete(ask);
  }, []);
  const checks = useMemo(() => ({ typed, pressed, join }), [typed, pressed, join]);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const wrong = [...asks.current].map((ask) => ask()).filter((field) => field !== null);
    if (wrong.length > 0) {
      setPressed(true);
      // The first one as the page shows them, whatever the order they joined in.
      wrong.sort((a, b) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1));
      wrong[0]?.focus();
      return;
    }
    onSubmit(event);
  }

  return (
    <ChecksContext.Provider value={checks}>
      <form
        {...rest}
        noValidate
        onSubmit={submit}
        onChange={(event) => {
          setTyped((n) => n + 1);
          onChange?.(event);
        }}
      >
        {children}
      </form>
    </ChecksContext.Provider>
  );
}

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
    <CheckedForm onSubmit={(event) => void send(event)}>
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
    </CheckedForm>
  );
}

interface FieldProps extends InputHTMLAttributes<HTMLInputElement> {
  name: string;
  label: string;
  hint?: ReactNode;
  /** What is wrong with what was typed, shown under the field. It goes before the field's own checks. */
  problem?: string;
  /**
   * A rule of this field's own. Gets what was typed (without spaces around it, except for a
   * password) and the whole form, and answers what is wrong in a full sentence, or nothing.
   * It isn't asked about an empty field.
   */
  check?: (value: string, form: FormData) => string | undefined;
  /** What to say when a required field is empty, if "This can't be left empty." says too little. */
  missing?: string;
}

/** What is wrong with one field as it stands, by the rules its own attributes give. */
export function fieldMessage(
  input: HTMLInputElement,
  rules: Pick<FieldProps, "required" | "minLength" | "min" | "max" | "type" | "check" | "missing">,
): string {
  const secret = rules.type === "password";
  // A chosen file has no text to read: its name stands for it.
  const text = rules.type === "file" ? (input.files?.[0]?.name ?? "") : input.value;
  const value = secret ? text : text.trim();
  if (rules.type === "number" && input.validity?.badInput) return "Enter a number.";
  if (value === "") return rules.required === false ? "" : (rules.missing ?? "This can't be left empty.");
  if (rules.minLength !== undefined && value.length < rules.minLength) {
    return `Use at least ${rules.minLength} characters. That's ${value.length} so far.`;
  }
  if (rules.type === "number") {
    const number = Number(value);
    const min = rules.min === undefined || rules.min === "" ? undefined : Number(rules.min);
    const max = rules.max === undefined || rules.max === "" ? undefined : Number(rules.max);
    if (!Number.isFinite(number)) return "Enter a number.";
    if ((min !== undefined && number < min) || (max !== undefined && number > max)) {
      if (min !== undefined && max !== undefined) return `Enter a number from ${min} to ${max}.`;
      return min !== undefined ? `Enter ${min} or more.` : `Enter ${max} or less.`;
    }
  }
  if (rules.type === "email" && !/^[^\s@]+@[^\s@]+$/.test(value)) return "Enter an email address, such as name@example.com.";
  if (rules.type === "url" && !/^https?:\/\/[^\s/]+/i.test(value)) return "Enter an address that starts with http:// or https://.";
  return rules.check?.(value, input.form ? new FormData(input.form) : new FormData()) ?? "";
}

export function Field({ label, hint, problem, check, missing, onBlur, onChange, ...input }: FieldProps) {
  const hintId = `${input.name}-hint`;
  const problemId = `${input.name}-problem`;
  const checks = useContext(ChecksContext);
  const box = useRef<HTMLInputElement>(null);
  // A field keeps quiet until the person has left it, or pressed the button.
  const [left, setLeft] = useState(false);
  const [, look] = useState(0);
  const rules = { required: input.required, minLength: input.minLength, min: input.min, max: input.max, type: input.type, check, missing };
  const latest = useRef(rules);
  latest.current = rules;

  const join = checks?.join;
  useEffect(
    () =>
      join?.(() => {
        const here = box.current;
        if (!here || fieldMessage(here, latest.current) === "") return null;
        setLeft(true);
        return here;
      }),
    [join],
  );

  // What was typed is read from the field itself, so this works whether or not the page holds the value.
  const own = (left || checks?.pressed) && box.current ? fieldMessage(box.current, rules) : "";
  const wrong = problem || own;
  const described = [wrong ? problemId : "", hint ? hintId : ""].filter(Boolean).join(" ");
  return (
    <div className="field">
      <label htmlFor={input.name}>{label}</label>
      <input
        id={input.name}
        required
        aria-describedby={described || undefined}
        aria-invalid={wrong ? true : undefined}
        {...input}
        ref={box}
        onBlur={(event) => {
          setLeft(true);
          onBlur?.(event);
        }}
        onChange={(event) => {
          look((n) => n + 1);
          onChange?.(event);
        }}
      />
      {wrong && (
        <p id={problemId} className="bad" role="alert">
          {wrong}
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

/** A check for the second of two fields that must hold the same, such as a password typed twice. */
export function sameAs(other: string, message: string) {
  return (value: string, form: FormData) => (value === form.get(other) ? undefined : message);
}

/** The time zone of this browser, such as "Australia/Sydney". */
export function ownZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** Every time zone to choose from: this browser's first, then the one in force, UTC and the rest by name. */
export function zoneChoices(current?: string): string[] {
  let all: string[] = [];
  try {
    all = Intl.supportedValuesOf("timeZone");
  } catch {
    // An older browser: its own zone, the saved one and UTC are still offered.
  }
  return [...new Set([ownZone(), current || "", "UTC", ...all])].filter(Boolean);
}

interface ZoneFieldProps {
  name: string;
  label?: string;
  hint?: ReactNode;
  /** The zone in force. Without onChange it is only where the list starts. */
  value?: string;
  onChange?: (zone: string) => void;
}

/** A time zone, chosen from a list instead of typed: nobody has to spell "Australia/Sydney". */
export function ZoneField({ name, label = "Time zone", hint, value, onChange }: ZoneFieldProps) {
  const hintId = `${name}-hint`;
  const start = value || ownZone();
  const own = ownZone();
  return (
    <div className="field">
      <label htmlFor={name}>{label}</label>
      <select
        id={name}
        name={name}
        aria-describedby={hint ? hintId : undefined}
        {...(onChange ? { value: start, onChange: (event) => onChange(event.target.value) } : { defaultValue: start })}
      >
        {zoneChoices(value).map((zone) => (
          <option key={zone} value={zone}>
            {zone === own ? `${zone} (this device)` : zone}
          </option>
        ))}
      </select>
      {hint && (
        <p id={hintId} className="muted">
          {hint}
        </p>
      )}
    </div>
  );
}

/** A check for the ID of a Proxmox or Proxmox Backup Server API token, which is written user@realm!name. */
export function tokenId(example: string) {
  return (value: string) =>
    /^[^\s@!]+@[^\s@!]+![^\s@!]+$/.test(value) ? undefined : `A token ID has the form user@realm!name, such as ${example}.`;
}
