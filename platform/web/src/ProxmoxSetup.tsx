import { useRef, useState } from "react";
import { proxmoxSetupCommand, type LevelResult, type SetupChoice } from "./api";
import { copyText, selectText } from "./copyText";

const levelWords: Record<LevelResult["level"], string> = {
  look: "Seeing the server",
  control: "Controlling guests",
  create: "Creating guests",
};

/** Says which tokens of a setup code could not be saved, and why. */
export function LevelProblems({ levels }: { levels: LevelResult[] }) {
  const failed = levels.filter((level) => level.problem);
  if (failed.length === 0) return null;
  return (
    <div role="alert" className="bad">
      <p>Some of the setup code couldn't be used:</p>
      <ul className="plain">
        {failed.map((level) => (
          <li key={level.level}>
            {levelWords[level.level]}: {level.problem}
          </li>
        ))}
      </ul>
    </div>
  );
}

interface SetupCommandProps {
  /** Tells the fields of one panel from those of another. */
  id: string;
  /** A new connection always needs the account for looking. */
  withLook: boolean;
  /** What is ticked at first. */
  control?: boolean;
  create?: boolean;
}

/**
 * Lets the person choose what IBRAMENU may do on a Proxmox server, and shows
 * the one command that sets up the accounts for it. The command prints a
 * setup code, which the form below this takes.
 */
export function SetupCommand({ id, withLook, control: controlAtFirst = false, create: createAtFirst = false }: SetupCommandProps) {
  const [control, setControl] = useState(controlAtFirst);
  const [create, setCreate] = useState(createAtFirst);
  const [templates, setTemplates] = useState(false);
  const [guests, setGuests] = useState("");
  const [storages, setStorages] = useState("");
  const [command, setCommand] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const commandText = useRef<HTMLPreElement>(null);

  // A command on the page always matches the choices above it.
  function change<T>(set: (value: T) => void) {
    return (value: T) => {
      set(value);
      setCommand("");
      setCopied("");
      setProblem("");
    };
  }

  async function show() {
    const words = (text: string) => text.split(/[\s,]+/).filter(Boolean);
    const numbers = words(guests);
    if (numbers.some((word) => !/^\d{3,9}$/.test(word))) {
      setProblem("List the guests by their numbers, such as 101, 105.");
      return;
    }
    const choice: SetupChoice = { look: withLook, control, create };
    if (create && templates) choice.templates = true;
    if (numbers.length > 0) choice.guests = numbers.map(Number);
    if (words(storages).length > 0) choice.storages = words(storages);
    setBusy(true);
    setProblem("");
    try {
      setCommand(await proxmoxSetupCommand(choice));
      setCopied("");
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function copy() {
    if (await copyText(command)) {
      setCopied("yes");
      return;
    }
    // The browser did not allow it: mark the command, so one key press copies it.
    selectText(commandText.current);
    setCopied("no");
  }

  const field = (name: string) => `${name}-${id}`;

  return (
    <div className="setup">
      <div className="field" role="group" aria-labelledby={field("levels")}>
        <label id={field("levels")}>What may IBRAMENU do on this server?</label>
        {withLook && (
          <label className="choice">
            <input type="checkbox" checked disabled /> See everything{" "}
            <span className="muted">(nodes, guests, storage and backups; it can't change anything)</span>
          </label>
        )}
        <label className="choice">
          <input type="checkbox" checked={control} onChange={(event) => change(setControl)(event.target.checked)} /> Control
          guests <span className="muted">(start, stop and restart them, manage snapshots, run backups)</span>
        </label>
        <label className="choice">
          <input type="checkbox" checked={create} onChange={(event) => change(setCreate)(event.target.checked)} /> Create
          guests{" "}
          <span className="muted">
            (new containers and virtual machines, and backups restored as new guests; in Proxmox, the privilege to create also allows deleting)
          </span>
        </label>
        {create && (
          <label className="choice sub">
            <input type="checkbox" checked={templates} onChange={(event) => change(setTemplates)(event.target.checked)} /> Download
            container templates{" "}
            <span className="muted">(from the Create page; this privilege also allows adding and removing templates and ISO images on your storage)</span>
          </label>
        )}
        <p className="muted">
          Each choice gets its own Proxmox account. You can change this later.
        </p>
      </div>

      {(control || create) && (
        <details>
          <summary>Limit this to certain guests or storage</summary>
          <div className="field">
            <label htmlFor={field("guests")}>Only these guests</label>
            <input
              id={field("guests")}
              value={guests}
              onChange={(event) => change(setGuests)(event.target.value)}
              inputMode="numeric"
              autoComplete="off"
              aria-describedby={field("guests-hint")}
            />
            <p id={field("guests-hint")} className="muted">
              Guest numbers such as 101, 105. Leave it empty for every guest. This limits controlling. Creating always
              covers all guests, because a new guest gets a new number.
            </p>
          </div>
          <div className="field">
            <label htmlFor={field("storages")}>Only these storages</label>
            <input
              id={field("storages")}
              value={storages}
              onChange={(event) => change(setStorages)(event.target.value)}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              aria-describedby={field("storages-hint")}
            />
            <p id={field("storages-hint")} className="muted">
              Storage names as in Proxmox, such as local, backups. Empty means every storage. Limits where backups and new guests' disks can go.
            </p>
          </div>
        </details>
      )}

      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!command && (
        <div className="row">
          <button type="button" aria-disabled={busy} onClick={() => !busy && void show()}>
            {busy ? "One moment…" : "Show the command"}
          </button>
        </div>
      )}
      {command && (
        <>
          <p>
            Paste this into your Proxmox server's shell (in the Proxmox web interface: your node, then Shell) and press Enter.
          </p>
          <pre className="script" data-testid={field("setup-command")} ref={commandText} tabIndex={0}>
            {command}
          </pre>
          <div className="row">
            <button type="button" onClick={() => void copy()}>
              {copied === "yes" ? "Copied" : "Copy the command"}
            </button>
            {/* Nothing is running here, so it doesn't get the class "working", which shows a spinner. */}
            <span aria-live="polite" className={copied === "no" ? "bad" : "muted"}>
              {copied === "no" &&
                "Copy blocked by the browser. The command is selected: press Ctrl+C (Cmd+C on a Mac)."}
            </span>
          </div>
          <p className="muted">
            When it finishes, it prints a setup code starting with <code>ibramenu-pve-</code>. Copy that whole line into the field below. Existing accounts and your own tokens are left as they are.
          </p>
        </>
      )}
    </div>
  );
}
