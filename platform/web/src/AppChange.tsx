import { useEffect, useRef, useState, type FormEvent } from "react";
import { applyApp, planApp, type AppMode, type AppPlan, type CatalogueApp, type CatalogueInput, type HostApp, type HostJob } from "./api";

/** What each kind of special access means for the server, in plain words. */
export const accessWords: Record<string, string> = {
  "docker-socket": "Controls Docker on the server, which equals full control of the server",
  "host-network": "Uses the server's network directly, instead of a network of its own",
  privileged: "Runs with almost no separation from the server",
  capability: "Gets an extra permission of the server's kernel",
  device: "Uses a device of the server",
  "host-path": "Reads or writes a fixed file or folder of the server",
};

/** Settings that every app has. They are filled in from the server itself. */
const builtIns: CatalogueInput[] = [
  { name: "HOST_ADDRESS", type: "text", label: "Address people reach this server at", advanced: true },
  { name: "TZ", type: "text", label: "Time zone", advanced: true },
  { name: "PUID", type: "number", label: "User ID that owns the app's files", advanced: true },
  { name: "PGID", type: "number", label: "Group ID that owns the app's files", advanced: true },
  { name: "SHARED_NETWORK", type: "text", label: "Docker network shared with a reverse proxy", advanced: true },
];

const modeWords: Record<AppMode, { title: string; button: string }> = {
  install: { title: "Install", button: "Install" },
  update: { title: "Update or change", button: "Update" },
  adopt: { title: "Take over", button: "Take over" },
};

const checkWords = { ok: "Fine", warning: "Note", stop: "In the way" };

const fromWords: Record<string, string> = {
  chosen: "your choice",
  default: "the usual value",
  kept: "as it is now",
  "version-2": "from IBRAMENU 2",
  new: "will be created on the server",
};

interface Props {
  hostId: number;
  hostName: string;
  app: CatalogueApp;
  mode: AppMode;
  /** The app as it is on the server, for an update. */
  current?: HostApp;
  /** What the server's policy allows apps. */
  allowed: string[];
  onStarted: (job: HostJob) => void;
  onClose: () => void;
}

/** One app, what it needs, its settings, and the check before it is installed. */
export function AppChange({ hostId, hostName, app, mode, current, allowed, onStarted, onClose }: Props) {
  // What the server would use if the person chose nothing.
  const [usual, setUsual] = useState<Record<string, string>>();
  const [values, setValues] = useState<Record<string, string>>({});
  const [plan, setPlan] = useState<AppPlan>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const words = modeWords[mode];
  const inputs = [...app.inputs, ...builtIns];
  // The list of the server's apps is read again now and then. That must not
  // empty a form that someone is filling in.
  const settings = useRef(current?.values);
  settings.current = current?.values;

  // The form starts with what the server works out itself: its address and
  // time zone, the app's settings as they are, or what IBRAMENU 2 used.
  useEffect(() => {
    let stopped = false;
    const start: Record<string, string> = {};
    for (const input of app.inputs) {
      if (input.default !== undefined) start[input.name] = input.default;
    }
    Object.assign(start, settings.current);
    setValues(start);
    setUsual(undefined);
    setPlan(undefined);
    setProblem("");
    planApp(hostId, app.id, mode, {})
      .then((first) => {
        if (stopped) return;
        const known: Record<string, string> = {};
        for (const value of first.values) {
          if (!value.secret && value.value !== undefined) known[value.name] = value.value;
        }
        setUsual(known);
        setValues((before) => ({ ...before, ...known }));
      })
      .catch(() => {
        // An app with a setting that must be filled in has no plan yet.
        if (!stopped) setUsual({});
      });
    return () => {
      stopped = true;
    };
  }, [hostId, app, mode]);

  // The panel opens below a long list, so it is brought into view.
  const panel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    panel.current?.scrollIntoView?.({ block: "start", behavior: "smooth" });
  }, [app, mode]);

  /** Only what differs from what the server would use anyway is sent. */
  function chosen(): Record<string, string> {
    const out: Record<string, string> = {};
    for (const input of inputs) {
      const value = (values[input.name] ?? "").trim();
      if (value !== "" && value !== usual?.[input.name]) out[input.name] = value;
    }
    return out;
  }

  function set(name: string, value: string) {
    setValues((before) => ({ ...before, [name]: value }));
    setPlan(undefined); // what was checked is no longer what would be done
    setProblem("");
  }

  async function check(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      setPlan(await planApp(hostId, app.id, mode, chosen()));
    } catch (error) {
      setPlan(undefined);
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function apply() {
    if (busy || !plan?.ok) return;
    setBusy(true);
    setProblem("");
    try {
      onStarted(await applyApp(hostId, app.id, mode, app.recipe, chosen()));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  const field = (input: CatalogueInput) => {
    const id = `app-${input.name}`;
    const value = values[input.name] ?? "";
    const kept = input.type === "password" && mode !== "install";
    return (
      <div className="field" key={input.name}>
        <label htmlFor={id}>{input.label}</label>
        {input.type === "choice" || input.type === "boolean" ? (
          <select id={id} value={value} onChange={(event) => set(input.name, event.target.value)}>
            {(input.type === "boolean" ? ["true", "false"] : (input.choices ?? [])).map((choice) => (
              <option key={choice}>{choice}</option>
            ))}
          </select>
        ) : (
          <input
            id={id}
            value={value}
            type={input.type === "password" ? "password" : "text"}
            inputMode={input.type === "port" || input.type === "number" ? "numeric" : undefined}
            autoComplete="off"
            required={input.required && !kept}
            aria-describedby={input.help || kept ? `${id}-hint` : undefined}
            onChange={(event) => set(input.name, event.target.value)}
          />
        )}
        {(input.help || kept) && (
          <p id={`${id}-hint`} className="muted">
            {input.help}
            {kept && " Leave it empty to keep the one that is saved on the server."}
          </p>
        )}
      </div>
    );
  };

  const basic = inputs.filter((input) => !input.advanced);
  const advanced = inputs.filter((input) => input.advanced);
  const missing = app.access.filter((access) => !allowed.includes(access.type) && !allowed.includes(`${access.type}:${access.value ?? ""}`));

  return (
    <div className="confirm" role="group" aria-label={`${words.title} ${app.name}`} ref={panel}>
      <h3>
        {words.title} {app.name} on {hostName}
      </h3>
      <p>
        {app.description || app.summary}{" "}
        {app.website && (
          <a href={app.website} target="_blank" rel="noreferrer">
            {app.website.replace(/^https?:\/\//, "")}
          </a>
        )}
      </p>
      {app.untested && (
        <p role="note">
          <strong>Not tested yet.</strong> The recipe of {app.name} has passed the checks of its format, but nobody has started it yet. Try
          it on a server that does not matter first, and please report how it went.
        </p>
      )}
      {(app.accounts ?? []).length > 0 && (
        <>
          <p>Before you start, you need:</p>
          <ul className="plain">
            {(app.accounts ?? []).map((account) => (
              <li key={account}>{account}</li>
            ))}
          </ul>
        </>
      )}
      {(app.conflicts ?? []).length > 0 && <p>It cannot be on a server together with {(app.conflicts ?? []).join(" or ")}.</p>}
      {mode === "adopt" && (
        <p>
          IBRAMENU 2 installed this app on {hostName}. Taking it over leaves its data where it is and replaces its Compose file with the
          one of IBRAMENU 3. The files of IBRAMENU 2 are kept, and put back if the app does not start. {app.version2Notes}
        </p>
      )}
      {mode === "update" && (app.backupFirst || app.upgradeNotes) && (
        <p>
          {app.backupFirst && "Make a backup of the app's data first: a newer version may convert it, and that cannot be turned back. "}
          {app.upgradeNotes}
        </p>
      )}

      <h4>What it reaches on the server</h4>
      {app.access.length === 0 ? (
        <p>Nothing special. It runs as a normal container and sees only its own folders, listed below.</p>
      ) : (
        <ul className="plain" aria-label="Special access">
          {app.access.map((access) => (
            <li key={access.type + (access.value ?? "")}>
              <strong className="bad">
                {accessWords[access.type] ?? access.type}
                {access.value ? ` (${access.value})` : ""}.
              </strong>{" "}
              {access.reason}
            </li>
          ))}
        </ul>
      )}
      {missing.length > 0 && (
        <p role="note">
          {hostName} does not allow this to apps yet, so the check below will stop. To allow it, root on {hostName} adds{" "}
          <code>{missing.map((access) => `"${access.type}${access.value ? `:${access.value}` : ""}"`).join(", ")}</code> to{" "}
          <code>"app_access"</code> in <code>/etc/ibramenu-agent/policy.json</code>.
        </p>
      )}
      <ul className="plain" aria-label="What it keeps and uses">
        {app.storage.map((storage) => (
          <li key={storage.label}>
            {storage.label}: <code>{storage.where}</code>
            {storage.backup ? ", worth backing up" : ", can be made again"}
          </li>
        ))}
        {(app.secrets ?? []).map((secret) => (
          <li key={secret}>{secret}: created on the server, and never sent to IBRAMENU</li>
        ))}
        <li>
          Images: <code className="wrap">{app.images.join(", ")}</code>
        </li>
        {app.memoryMb ? <li>Memory: about {app.memoryMb} MB</li> : null}
      </ul>

      <form onSubmit={(event) => void check(event)}>
        <h4>Settings</h4>
        {!usual && <p role="status">Asking {hostName} for its usual values…</p>}
        {basic.map(field)}
        <details>
          <summary>More settings</summary>
          {advanced.map(field)}
        </details>
        <div className="row">
          <button type="submit" className={plan?.ok ? undefined : "main"} aria-disabled={busy}>
            {busy && !plan ? "Checking…" : `Check on ${hostName}`}
          </button>
          <button type="button" className="quiet" onClick={onClose}>
            Close
          </button>
        </div>
      </form>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}

      {plan && (
        <div role="group" aria-label="What will happen">
          <h4>Checked on {hostName}</h4>
          <ul className="plain">
            {plan.checks.map((check) => (
              <li key={check.text}>
                <strong className={check.state === "stop" ? "bad" : check.state === "ok" ? "good" : undefined}>{checkWords[check.state]}:</strong>{" "}
                {check.text}
              </li>
            ))}
          </ul>
          {(plan.images ?? []).length > 0 && (
            <p>
              Versions: <code className="wrap">{plan.images?.join(", ")}</code>
            </p>
          )}
          {(plan.mounts ?? []).length > 0 && (
            <p>
              IBRAMENU 2 gave the app these folders. Compare them with the settings above before you go on:{" "}
              <code className="wrap">{plan.mounts?.join(", ")}</code>
            </p>
          )}
          <details>
            <summary>The values that will be written</summary>
            <div className="scroll">
              <table aria-label="Values that will be written">
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col">Value</th>
                    <th scope="col">From</th>
                  </tr>
                </thead>
                <tbody>
                  {plan.values.map((value) => (
                    <tr key={value.name}>
                      <th scope="row">{value.name}</th>
                      <td>{value.secret ? "Not shown" : value.value}</td>
                      <td>{fromWords[value.from] ?? value.from}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </details>
          {plan.ok ? (
            <>
              <h4>What will happen</h4>
              <ol>
                {plan.steps.map((step) => (
                  <li key={step}>{step}</li>
                ))}
              </ol>
              <div className="row">
                <button type="button" className="main" aria-disabled={busy} onClick={() => void apply()}>
                  {busy ? "One moment…" : `${words.button} ${app.name} on ${hostName}`}
                </button>
              </div>
            </>
          ) : (
            <p className="bad">Nothing was changed. Put right what is in the way, then check again.</p>
          )}
        </div>
      )}
    </div>
  );
}
