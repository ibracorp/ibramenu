import { AllowCommand } from "./Allow";
import { useEffect, useRef, useState } from "react";
import { CheckedForm, Field } from "./Form";
import { ReachNote } from "./Reach";
import { useCan } from "./Role";
import { applyApp, planApp, type AppMode, type AppPlan, type CatalogueApp, type CatalogueInput, type HostApp, type HostJob } from "./api";

/** What each kind of special access means for the server, in plain words. */
export const accessWords: Record<string, string> = {
  "docker-socket": "Controls Docker on the server, which amounts to full control of the server",
  "host-network": "Uses the server's network directly instead of its own",
  privileged: "Runs privileged, with almost no isolation from the server",
  capability: "Gets an extra kernel capability",
  device: "Uses one of the server's devices",
  "host-path": "Reads or writes a specific file or folder on the server",
};

/** Settings that every app has. They are filled in from the server itself. */
const builtIns: CatalogueInput[] = [
  { name: "HOST_ADDRESS", type: "text", label: "Address people use to reach this server", advanced: true },
  { name: "TZ", type: "text", label: "Time zone", advanced: true },
  { name: "PUID", type: "number", label: "User ID that owns the app's files (PUID)", advanced: true },
  { name: "PGID", type: "number", label: "Group ID that owns the app's files (PGID)", advanced: true },
  { name: "SHARED_NETWORK", type: "text", label: "Docker network shared with your reverse proxy", advanced: true },
];

/** The built-in value that says which address of the server an app's ports listen on. */
const bindName = "BIND_ADDRESS";

/** A port is a whole number from 1 to 65535. */
const portCheck = (value: string) => (/^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= 65535 ? undefined : "Enter a port from 1 to 65535.");
const numberCheck = (value: string) => (/^-?\d+$/.test(value) ? undefined : "Enter a whole number.");

/** Whether an address is the server itself, which no other device can reach. */
function isLocal(address: string): boolean {
  return address.startsWith("127.") || address === "::1";
}

const modeWords: Record<AppMode, { title: string; button: string }> = {
  install: { title: "Install", button: "Install" },
  update: { title: "Update or change", button: "Update" },
  adopt: { title: "Take over", button: "Take over" },
};

const checkWords = { ok: "OK", warning: "Warning", stop: "Blocked" };

const fromWords: Record<string, string> = {
  chosen: "your choice",
  default: "default",
  kept: "current value",
  "version-2": "from IBRAMENU 2",
  new: "generated on the server",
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
  // The addresses the server says it has, for the choice of where the app listens.
  const [addresses, setAddresses] = useState<string[]>([]);
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  // An update to a newer version copies the app's data first, unless the
  // person turns that off.
  const newer = mode === "update" && current?.updateReady === true;
  const [copyData, setCopyData] = useState(true);
  const skipData = newer && !copyData;
  const words = modeWords[mode];
  const bind = (values[bindName] ?? "").trim();
  const inputs = [...app.inputs, ...builtIns];
  // An operator updates an app as it is. Its settings are for administrators.
  const can = useCan();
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
        setAddresses(first.addresses ?? []);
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

  const more = useRef<HTMLDetailsElement>(null);
  // The panel opens below a long list, so it is brought into view.
  const panel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    panel.current?.scrollIntoView?.({ block: "start", behavior: "smooth" });
  }, [app, mode]);

  /** Only what differs from what the server would use anyway is sent. */
  function chosen(): Record<string, string> {
    const out: Record<string, string> = {};
    if (!can.admin) return out;
    for (const input of inputs) {
      const value = (values[input.name] ?? "").trim();
      if (value !== "" && value !== usual?.[input.name]) out[input.name] = value;
    }
    // Every address is written as nothing, so this one is also sent when it is empty.
    if (app.binds && bind !== (usual?.[bindName] ?? "")) out[bindName] = bind;
    return out;
  }

  function set(name: string, value: string) {
    setValues((before) => ({ ...before, [name]: value }));
    setPlan(undefined); // what was checked is no longer what would be done
    setProblem("");
  }

  async function check() {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      const checked = await planApp(hostId, app.id, mode, chosen(), skipData);
      if ((checked.addresses ?? []).length > 0) setAddresses(checked.addresses ?? []);
      setPlan(checked);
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
      onStarted(await applyApp(hostId, app.id, mode, app.recipe, chosen(), skipData));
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
    const hint =
      input.help || kept ? (
        <>
          {input.help}
          {kept && " Leave it empty to keep the one already saved on the server."}
        </>
      ) : undefined;
    if (input.type === "choice" || input.type === "boolean") {
      return (
        <div className="field" key={input.name}>
          <label htmlFor={id}>{input.label}</label>
          <select id={id} value={value} aria-describedby={hint ? `${id}-hint` : undefined} onChange={(event) => set(input.name, event.target.value)}>
            {(input.type === "boolean" ? ["true", "false"] : (input.choices ?? [])).map((choice) => (
              <option key={choice}>{choice}</option>
            ))}
          </select>
          {hint && (
            <p id={`${id}-hint`} className="muted">
              {hint}
            </p>
          )}
        </div>
      );
    }
    return (
      <Field
        key={input.name}
        name={id}
        label={input.label}
        hint={hint}
        value={value}
        type={input.type === "password" ? "password" : "text"}
        inputMode={input.type === "port" || input.type === "number" ? "numeric" : undefined}
        autoComplete="off"
        required={Boolean(input.required && !kept)}
        check={input.type === "port" ? portCheck : input.type === "number" ? numberCheck : undefined}
        onChange={(event) => set(input.name, event.target.value)}
      />
    );
  };

  // Where the app's ports listen: every address of the server, one of them, or the server itself.
  const places = [...addresses];
  if (bind !== "" && !isLocal(bind) && !places.includes(bind)) places.push(bind);
  const local = isLocal(bind) ? bind : "127.0.0.1";
  const bindField = (
    <div className="field">
      <label htmlFor="app-bind">Where it can be opened from</label>
      <select id="app-bind" value={bind} aria-describedby="app-bind-hint" onChange={(event) => set(bindName, event.target.value)}>
        <option value="">Every address of {hostName}</option>
        {places.map((address) => (
          <option key={address} value={address}>
            Only {address}
          </option>
        ))}
        <option value={local}>Only {hostName} itself</option>
      </select>
      <p id="app-bind-hint" className="muted">
        {bind === ""
          ? `${app.name} answers on every address ${hostName} has. Choose one, such as its Tailscale address, to keep the app off the others.`
          : isLocal(bind)
            ? `Other devices can't open ${app.name}. Choose this when a reverse proxy or a tunnel on ${hostName} sits in front of it.`
            : `${app.name} only answers on ${bind}. If ${hostName} gets another address later, change this, or the app won't start.`}
      </p>
    </div>
  );

  // The address the server itself reports, not one typed into the form: apps are
  // opened on every address the server has, whatever the links are built from.
  const address = usual?.HOST_ADDRESS ?? plan?.values.find((value) => value.name === "HOST_ADDRESS" && value.from === "default")?.value;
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
          <strong>Not tested yet.</strong> Nobody has run the {app.name} recipe yet. Try it on a server you don't mind breaking, and let us know how it went.
        </p>
      )}
      {(app.accounts ?? []).length > 0 && (
        <>
          <p>Before you start, you'll need:</p>
          <ul className="plain">
            {(app.accounts ?? []).map((account) => (
              <li key={account}>{account}</li>
            ))}
          </ul>
        </>
      )}
      {(app.conflicts ?? []).length > 0 && <p>It can't run on the same server as {(app.conflicts ?? []).join(" or ")}.</p>}
      {mode === "adopt" && (
        <p>
          IBRAMENU 2 installed this app on {hostName}. Taking it over leaves its data where it is and replaces its Compose file with the IBRAMENU 3 one. The IBRAMENU 2 files are kept, and restored if the app doesn't start. {app.version2Notes}
        </p>
      )}
      {newer && (
        <p>
          A newer version can change the app's data in a way the current version can't read. So before the update, IBRAMENU saves a restore point: the current
          version, its settings and a copy of its data. If the update goes wrong, you can undo it from this page.
        </p>
      )}
      {mode === "update" && app.upgradeNotes && (
        <p>
          {app.upgradeNotes}
          {app.updateByHand && ` Scheduled app updates leave ${app.name} to you for that reason.`}
        </p>
      )}
      {mode !== "update" && app.firstRun && (
        <p role="note">
          <strong>After installing.</strong> {app.firstRun}
        </p>
      )}

      <h4>Access to the server</h4>
      {app.access.length === 0 ? (
        <p>Nothing special. It runs as a normal container and only sees its own folders, listed below.</p>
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
          {hostName} doesn't allow apps this access yet, so the check below will be blocked. To allow it, run{" "}
          <AllowCommand change={`app-access+=${missing.map((access) => `${access.type}${access.value ? `:${access.value}` : ""}`).join(",")}`} /> on {hostName}, as root.
        </p>
      )}
      <ul className="plain" aria-label="Storage and resources">
        {app.storage.map((storage) => (
          <li key={storage.label}>
            {storage.label}: <code>{storage.where}</code>
            {storage.backup ? ", worth backing up" : ", can be recreated"}
          </li>
        ))}
        {(app.secrets ?? []).map((secret) => (
          <li key={secret}>{secret}: generated on the server and never sent to IBRAMENU</li>
        ))}
        <li>
          Images: <code className="wrap">{app.images.join(", ")}</code>
        </li>
        {app.memoryMb ? <li>Memory: about {app.memoryMb} MB</li> : null}
      </ul>

      <CheckedForm
        // A field that is wrong gets the keyboard, which it can't while its part of the form is folded away.
        onSubmitCapture={() => {
          const wrong = advanced.some((input) => {
            const value = (values[input.name] ?? "").trim();
            if (value === "") return Boolean(input.required) && !(input.type === "password" && mode !== "install");
            return Boolean(input.type === "port" ? portCheck(value) : input.type === "number" ? numberCheck(value) : undefined);
          });
          if (wrong && more.current) more.current.open = true;
        }}
        onSubmit={() => void check()}
      >
        <h4>Settings</h4>
        {can.admin ? (
          <>
            {!usual && <p role="status" className="working">Loading defaults from {hostName}…</p>}
            {basic.map(field)}
            {app.binds && bindField}
            <details ref={more}>
              <summary>Advanced settings</summary>
              {advanced.map(field)}
            </details>
          </>
        ) : (
          <p className="muted">The app keeps the settings it has now. Changing them is for administrators.</p>
        )}
        {newer && (
          <>
            <p>
              <label>
                <input
                  type="checkbox"
                  checked={copyData}
                  aria-describedby="app-copy-hint"
                  onChange={(event) => {
                    setCopyData(event.target.checked);
                    setPlan(undefined);
                    setProblem("");
                  }}
                />{" "}
                Copy the app's data before the update
              </label>
            </p>
            <p id="app-copy-hint" className={copyData ? "muted" : "bad"}>
              {copyData
                ? `The app is stopped while the copy is made, and the copy needs free space on ${hostName}. Folders you pointed the app at, such as a media library, aren't copied.`
                : "Without the copy, undoing the update only brings back the old version and settings. If the new version has changed the data, the old version may not start with it."}
            </p>
          </>
        )}
        <div className="row">
          <button type="submit" className={plan?.ok ? undefined : "main"} aria-disabled={busy}>
            {busy && !plan ? "Checking…" : `Check on ${hostName}`}
          </button>
          <button type="button" className="quiet" onClick={onClose}>
            Close
          </button>
        </div>
      </CheckedForm>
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
          {mode !== "update" && !isLocal(bind) && <ReachNote address={bind || address} hostName={hostName} apps={[app]} />}
          {(plan.images ?? []).length > 0 && (
            <p>
              Versions: <code className="wrap">{plan.images?.join(", ")}</code>
            </p>
          )}
          {(plan.mounts ?? []).length > 0 && (
            <p>
              IBRAMENU 2 gave the app these folders. Compare them with the settings above before you continue:{" "}
              <code className="wrap">{plan.mounts?.join(", ")}</code>
            </p>
          )}
          <details>
            <summary>Values that will be written</summary>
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
                      <td>{value.secret ? "Hidden" : value.value}</td>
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
                  {busy ? "Working…" : `${words.button} ${app.name} on ${hostName}`}
                </button>
              </div>
            </>
          ) : (
            <p className="bad">Nothing was changed. Fix the blocked items above, then check again.</p>
          )}
        </div>
      )}
    </div>
  );
}
