import { useCallback, useEffect, useRef, useState } from "react";
import {
  getScheduleRun,
  listSchedules,
  removeSchedule,
  runSchedule,
  saveSchedule,
  switchSchedule,
  type CheckName,
  type Maintenance,
  type Schedule,
  type ScheduleRequest,
  type ScheduleRun,
} from "./api";
import { Field, Form } from "./Form";
import { formatTime } from "./format";

const refreshEvery = 10_000; // milliseconds

const checkWords: Record<CheckName, [name: string, hint: string]> = {
  health: ["Health", "agent connected, disk space, failed services, a restart that is needed"],
  updates: ["Updates", "package updates that are waiting, and how many are security updates"],
  docker: ["Docker", "containers that are unhealthy or keep restarting, and newer images"],
  proxmox: ["Proxmox", "offline nodes, storage that is nearly full, guests that no backup job covers"],
};
const checkNames = Object.keys(checkWords) as CheckName[];

const dayWords = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
// Shown from Monday, as most calendars do.
const dayOrder = [1, 2, 3, 4, 5, 6, 0];

const windowChoices: [minutes: number, words: string][] = [
  [30, "30 minutes"],
  [60, "1 hour"],
  [120, "2 hours"],
  [180, "3 hours"],
  [240, "4 hours"],
  [360, "6 hours"],
  [480, "8 hours"],
  [720, "12 hours"],
];

/** Writes minutes the way the list of windows does, such as "2 hours". */
export const windowText = (minutes: number) =>
  windowChoices.find(([value]) => value === minutes)?.[1] ?? (minutes % 60 === 0 ? `${minutes / 60} hours` : `${minutes} minutes`);

const runWords: Record<ScheduleRun["state"], string> = {
  running: "Checking now…",
  ok: "Nothing needs attention",
  attention: "Needs attention",
  failed: "Failed",
  missed: "Missed",
  skipped: "Skipped",
};

/** The time zone of this browser, such as "Australia/Sydney". */
export function ownZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** Says on which days a schedule runs, such as "Monday to Friday". */
export function daysText(days: number[]): string {
  const chosen = dayOrder.filter((day) => days.includes(day));
  if (chosen.length === 7) return "Every day";
  if (chosen.join() === "1,2,3,4,5") return "Monday to Friday";
  if (chosen.join() === "6,0") return "Saturday and Sunday";
  const names = chosen.map((day) => dayWords[day] ?? "");
  return names.length < 2 ? (names[0] ?? "") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

/** Says what a schedule looks at or installs, and where, in one line. */
export function scopeText(schedule: ScheduleRequest, servers: Maintenance["servers"]): string {
  if (schedule.kind === "patch") {
    const what = schedule.securityOnly ? "security updates" : "all waiting updates";
    if (schedule.allServers) return `Installs ${what} on every Linux server that allows changes, in the order of their names`;
    const names = schedule.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "a server that was removed");
    return `Installs ${what} on ${names.join(", then ")}`;
  }
  const what = schedule.checks.map((name) => checkWords[name]?.[0].toLowerCase() ?? name);
  const linux = schedule.checks.some((name) => name !== "proxmox");
  let where = "";
  if (linux && schedule.allServers) {
    where = " on every Linux server";
  } else if (linux) {
    const names = schedule.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "a server that was removed");
    where = ` on ${names.join(", ")}`;
  }
  return `Checks ${what.join(", ")}${where}`;
}

export function MaintenancePage() {
  const [data, setData] = useState<Maintenance>();
  const [problem, setProblem] = useState("");
  const [report, setReport] = useState<number>();
  const [adding, setAdding] = useState<"check" | "patch">();

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const answer = await listSchedules(signal);
      if (signal?.aborted) return;
      setData(answer);
      setProblem("");
    } catch (error) {
      if (!signal?.aborted) setProblem((error as Error).message);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    const timer = setInterval(() => void load(controller.signal), refreshEvery);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  }, [load]);

  // A check is followed more closely while it is under way.
  const running = data?.runs.some((run) => run.state === "running") ?? false;
  useEffect(() => {
    if (!running) return;
    const timer = setInterval(() => void load(), 2_000);
    return () => clearInterval(timer);
  }, [running, load]);

  const shown = data?.runs.find((run) => run.id === report);

  return (
    <>
      <h1>Maintenance</h1>
      <p className="muted">
        A scheduled check looks at your servers at the times you choose and lists what needs attention. A check only
        looks: it never changes a server. A patch window installs waiting updates, and stays off until you turn it on
        with your password.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {data ? `This may be out of date. ${problem}` : problem}
        </p>
      )}
      {!data && !problem && <p role="status">Loading…</p>}
      {data && (
        <>
          <h2>Schedules</h2>
          {data.schedules.length === 0 ? (
            <p className="empty">No schedule yet. Add one below.</p>
          ) : (
            <ul className="cards">
              {data.schedules.map((schedule) => (
                <ScheduleCard
                  key={schedule.id}
                  schedule={schedule}
                  servers={data.servers}
                  onChanged={load}
                  onReport={setReport}
                />
              ))}
            </ul>
          )}
          <div className="row">
            {(["check", "patch"] as const).map((kind) => (
              <button key={kind} type="button" aria-expanded={adding === kind} onClick={() => setAdding(adding === kind ? undefined : kind)}>
                {kind === "check" ? "Add a scheduled check" : "Add a patch window"}
              </button>
            ))}
          </div>
          {adding && (
            <ScheduleForm
              key={adding}
              kind={adding}
              servers={data.servers}
              onSaved={async () => {
                setAdding(undefined);
                await load();
              }}
            />
          )}
          <h2>Latest results</h2>
          {data.runs.length === 0 ? (
            <p className="empty">Nothing has run yet.</p>
          ) : (
            <div className="scroll" tabIndex={0} role="region" aria-label="Latest results">
              <table>
                <thead>
                  <tr>
                    <th scope="col">Started</th>
                    <th scope="col">Schedule</th>
                    <th scope="col">Started by</th>
                    <th scope="col">Result</th>
                    <th scope="col">
                      <span className="hidden">Report</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {data.runs.map((run) => (
                    <tr key={run.id}>
                      <td>{formatTime(run.startedAt)}</td>
                      <th scope="row">{run.scheduleName}</th>
                      <td>{run.startedBy === "schedule" ? "Its schedule" : run.startedBy}</td>
                      <td className={stateClass(run)}>{resultText(run)}</td>
                      <td>
                        {hasReport(run) && (
                          <button
                            type="button"
                            aria-label={`Report of ${run.scheduleName}, ${formatTime(run.startedAt)}`}
                            aria-expanded={report === run.id}
                            onClick={() => setReport(report === run.id ? undefined : run.id)}
                          >
                            Report
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {shown && <ReportPanel key={shown.id} run={shown} onClose={() => setReport(undefined)} />}
        </>
      )}
    </>
  );
}

const hasReport = (run: ScheduleRun) => run.state === "ok" || run.state === "attention" || run.state === "failed";

const stateClass = (run: ScheduleRun) =>
  run.state === "ok" ? "good" : run.state === "running" || run.state === "skipped" ? "muted" : "bad";

/** Says how a run ended, in words. */
export function resultText(run: ScheduleRun): string {
  if (run.state === "running") return run.kind === "patch" ? "Installing updates now…" : runWords.running;
  if (run.state === "ok" || run.state === "attention") return run.detail ?? runWords[run.state];
  return run.detail ? `${runWords[run.state]}. ${run.detail}` : runWords[run.state];
}

interface CardProps {
  schedule: Schedule;
  servers: Maintenance["servers"];
  onChanged: () => Promise<void>;
  onReport: (run: number) => void;
}

function ScheduleCard({ schedule, servers, onChanged, onReport }: CardProps) {
  const [changing, setChanging] = useState(false);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [confirming, setConfirming] = useState(false);
  const patch = schedule.kind === "patch";
  const last = schedule.lastRun;
  const running = last?.state === "running";

  async function act(change: () => Promise<unknown>) {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      await change();
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <li>
      <div className="row">
        <strong>{schedule.name}</strong>
        {!patch && (
          <button
            type="button"
            aria-label={`Run ${schedule.name} now`}
            aria-disabled={running || busy}
            onClick={() => !running && void act(() => runSchedule(schedule.id))}
          >
            Run now
          </button>
        )}
        {patch && !schedule.enabled ? (
          <button type="button" aria-label={`Turn on ${schedule.name}`} aria-expanded={confirming} onClick={() => setConfirming(!confirming)}>
            Turn on
          </button>
        ) : (
          <button
            type="button"
            aria-label={`${schedule.enabled ? "Turn off" : "Turn on"} ${schedule.name}`}
            onClick={() => void act(() => switchSchedule(schedule.id, !schedule.enabled))}
          >
            {schedule.enabled ? "Turn off" : "Turn on"}
          </button>
        )}
        <button type="button" aria-label={`Change ${schedule.name}`} aria-expanded={changing} onClick={() => setChanging(!changing)}>
          Change
        </button>
        <button type="button" className="quiet" aria-label={`Remove ${schedule.name}`} onClick={() => setAsking(true)}>
          Remove
        </button>
      </div>
      <p>
        {scopeText(schedule, servers)}. {daysText(schedule.days)} at {schedule.time} ({schedule.zone})
        {patch && `, for up to ${windowText(schedule.windowMinutes ?? 0)}`}.
      </p>
      {schedule.enabled && schedule.nextDue ? (
        <p className="good">On. Next run: {formatTime(schedule.nextDue)}, in your own time.</p>
      ) : patch ? (
        <p className="muted">Off. Nothing is installed until you turn it on.</p>
      ) : (
        <p className="muted">Off. It runs only when you press Run now.</p>
      )}
      {confirming && !schedule.enabled && (
        <div className="confirm ask">
          <p>
            Turned on, {schedule.name} installs updates by itself, with nobody watching. It patches one server after the
            other, checks each one afterwards, and stops at the first that fails its check. It begins no further server
            once its window has ended, and it never restarts a server. Each server&apos;s own limit still applies.
          </p>
          <Form
            button="Yes, turn it on"
            onSend={async (values) => {
              await switchSchedule(schedule.id, true, String(values.get(`turn-on-${schedule.id}`) ?? ""));
              setConfirming(false);
              await onChanged();
            }}
            extra={
              <button type="button" onClick={() => setConfirming(false)}>
                No, leave it off
              </button>
            }
          >
            <Field name={`turn-on-${schedule.id}`} label="Your password, to confirm" type="password" autoComplete="current-password" />
          </Form>
        </div>
      )}
      {last && (
        <p className={stateClass(last)}>
          Last run, {formatTime(last.startedAt)}: {resultText(last)}{" "}
          {hasReport(last) && (
            <button type="button" className="quiet" aria-label={`Last report of ${schedule.name}`} onClick={() => onReport(last.id)}>
              See the report
            </button>
          )}
        </p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {asking && (
        <div className="confirm ask">
          <p>Remove the schedule {schedule.name}? Its results stay in the list below.</p>
          <div className="row">
            <button type="button" className="danger" onClick={() => void act(() => removeSchedule(schedule.id))}>
              Yes, remove
            </button>
            <button type="button" onClick={() => setAsking(false)}>
              No, keep it
            </button>
          </div>
        </div>
      )}
      {changing && (
        <div className="confirm">
          <ScheduleForm
            kind={schedule.kind}
            schedule={schedule}
            servers={servers}
            onSaved={async () => {
              setChanging(false);
              await onChanged();
            }}
          />
        </div>
      )}
    </li>
  );
}

const toggled = <T,>(list: T[], item: T, on: boolean) => (on ? [...list.filter((other) => other !== item), item] : list.filter((other) => other !== item));

interface FormProps {
  kind: "check" | "patch";
  /** The schedule to change. Left out: a new one. */
  schedule?: Schedule;
  servers: Maintenance["servers"];
  onSaved: () => Promise<void>;
}

function ScheduleForm({ kind, schedule, servers, onSaved }: FormProps) {
  const patch = kind === "patch";
  const fresh = (): ScheduleRequest => ({
    name: schedule?.name ?? "",
    kind,
    enabled: patch ? false : (schedule?.enabled ?? true),
    days: schedule?.days ?? (patch ? [0] : [0, 1, 2, 3, 4, 5, 6]),
    time: schedule?.time ?? (patch ? "03:00" : "06:00"),
    zone: schedule?.zone ?? ownZone(),
    checks: patch ? [] : (schedule?.checks ?? checkNames),
    windowMinutes: patch ? (schedule?.windowMinutes ?? 120) : undefined,
    securityOnly: patch ? (schedule?.securityOnly ?? true) : undefined,
    allServers: schedule?.allServers ?? true,
    // A server that was removed is not kept.
    servers: (schedule?.servers ?? []).filter((id) => servers.some((server) => server.id === id)),
  });
  const [values, setValues] = useState(fresh);
  const set = (change: Partial<ScheduleRequest>) => setValues((old) => ({ ...old, ...change }));
  // Each field needs a name of its own, because several forms can be open.
  const field = (name: string) => `schedule-${schedule?.id ?? "new"}-${name}`;
  const linux = patch || values.checks.some((name) => name !== "proxmox");
  const order = values.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "").join(", then ");

  async function send() {
    await saveSchedule({ ...values, servers: values.allServers ? [] : values.servers }, schedule?.id);
    if (!schedule) setValues(fresh());
    await onSaved();
  }

  return (
    <Form button={schedule ? "Save changes" : patch ? "Add patch window" : "Add schedule"} onSend={send}>
      {patch && (
        <p>
          A patch window installs the updates that are waiting when it starts, on one server after the other. Each
          server is checked after its updates, and the window stops at the first one that fails. It never restarts a
          server: the result says which ones need a restart.{" "}
          {schedule?.enabled
            ? "Saving a change turns this window off, so that you can look at it again before you turn it on."
            : "It is saved turned off."}
        </p>
      )}
      <Field
        name={field("name")}
        label="Name"
        value={values.name}
        maxLength={60}
        autoComplete="off"
        onChange={(event) => set({ name: event.target.value })}
        hint={schedule ? undefined : patch ? "Such as “Sunday night security updates”." : "Such as “Daily health check” or “Weekly update report”."}
      />
      {!patch && (
        <div className="field" role="group" aria-labelledby={field("checks")}>
          <label id={field("checks")}>What it looks at</label>
          {checkNames.map((name) => (
            <label key={name}>
              <input
                type="checkbox"
                checked={values.checks.includes(name)}
                onChange={(event) =>
                  set({ checks: checkNames.filter((other) => (other === name ? event.target.checked : values.checks.includes(other))) })
                }
              />{" "}
              {checkWords[name][0]} <span className="muted">({checkWords[name][1]})</span>
            </label>
          ))}
        </div>
      )}
      {linux && (
        <div className="field" role="group" aria-labelledby={field("servers")}>
          <label id={field("servers")}>Linux servers</label>
          <label>
            <input type="checkbox" checked={values.allServers} onChange={(event) => set({ allServers: event.target.checked })} /> Every
            Linux server{patch && " that allows changes to its system"}, also the ones you add later
            {patch && ", in the order of their names"}
          </label>
          {!values.allServers &&
            (servers.length === 0 ? (
              <p className="muted">No Linux server is added yet.</p>
            ) : (
              servers.map((server) => (
                <label key={server.id}>
                  <input
                    type="checkbox"
                    checked={values.servers.includes(server.id)}
                    onChange={(event) => set({ servers: toggled(values.servers, server.id, event.target.checked) })}
                  />{" "}
                  {server.name}
                  {patch && !server.canPatch && <span className="muted"> (does not allow changes to its system now)</span>}
                </label>
              ))
            ))}
          {patch && !values.allServers && values.servers.length > 1 && (
            <p className="muted">They are patched in the order you ticked them: {order}. Put the one that matters least first.</p>
          )}
        </div>
      )}
      {patch && (
        <label>
          <input type="checkbox" checked={values.securityOnly ?? true} onChange={(event) => set({ securityOnly: event.target.checked })} />{" "}
          Security updates only
        </label>
      )}
      <div className="field" role="group" aria-labelledby={field("days")}>
        <label id={field("days")}>Days</label>
        <div className="row">
          {dayOrder.map((day) => (
            <label key={day}>
              <input
                type="checkbox"
                checked={values.days.includes(day)}
                onChange={(event) => set({ days: toggled(values.days, day, event.target.checked) })}
              />{" "}
              {dayWords[day]}
            </label>
          ))}
        </div>
      </div>
      <Field
        name={field("time")}
        label="Time of day"
        type="time"
        className="short"
        value={values.time}
        onChange={(event) => set({ time: event.target.value })}
      />
      <Field
        name={field("zone")}
        label="Time zone"
        className="short"
        value={values.zone}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        onChange={(event) => set({ zone: event.target.value.trim() })}
        hint="The time above is meant in this zone, whatever the clock of the computer that runs IBRAMENU shows."
      />
      {patch ? (
        <div className="field">
          <label htmlFor={field("window")}>Window</label>
          <select
            id={field("window")}
            value={values.windowMinutes}
            aria-describedby={field("window-hint")}
            onChange={(event) => set({ windowMinutes: Number(event.target.value) })}
          >
            {windowChoices.map(([minutes, words]) => (
              <option key={minutes} value={minutes}>
                {words}
              </option>
            ))}
          </select>
          <p id={field("window-hint")} className="muted">
            No further server is begun once this long has passed since the start. A server that is being patched then
            finishes. If IBRAMENU is not running during the whole window, nothing is installed until the next one.
          </p>
        </div>
      ) : (
        <label>
          <input type="checkbox" checked={values.enabled} onChange={(event) => set({ enabled: event.target.checked })} /> On: run it
          by itself at these times
        </label>
      )}
    </Form>
  );
}

/** Shows what one check found. */
function ReportPanel({ run, onClose }: { run: ScheduleRun; onClose: () => void }) {
  const [full, setFull] = useState<ScheduleRun>();
  const [problem, setProblem] = useState("");
  const panel = useRef<HTMLDivElement>(null);

  // The report opens below the list, which can be far from the button that asked for it.
  useEffect(() => panel.current?.scrollIntoView?.({ block: "nearest", behavior: "smooth" }), [full]);

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const answer = await getScheduleRun(run.id, controller.signal);
        if (!controller.signal.aborted) setFull(answer);
      } catch (error) {
        if (!controller.signal.aborted) setProblem((error as Error).message);
      }
    })();
    return () => controller.abort();
  }, [run.id]);

  const systems = full?.report?.systems ?? [];
  const attention = systems.flatMap((system) =>
    system.findings.filter((finding) => finding.level === "attention").map((finding) => `${system.name}: ${finding.text}`),
  );

  return (
    <div className="confirm" role="group" aria-label="Report" ref={panel}>
      <div className="row">
        <strong>
          {run.scheduleName}, {formatTime(run.startedAt)}
        </strong>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!full && !problem && <p role="status">Loading…</p>}
      {full && (
        <>
          <p className={stateClass(full)}>{resultText(full)}</p>
          {attention.length > 0 && (
            <>
              <h3>Needs attention</h3>
              <ul className="attention">
                {attention.map((line) => (
                  <li key={line}>{line}</li>
                ))}
              </ul>
            </>
          )}
          {systems.length > 0 && <h3>{run.kind === "patch" ? "Server by server" : "Everything that was checked"}</h3>}
          {systems.map((system) => (
            <div key={`${system.kind} ${system.name}`}>
              <p>
                <strong>{system.name}</strong> <span className="muted">({system.kind === "linux" ? "Linux server" : "Proxmox"})</span>
              </p>
              <ul>
                {system.findings.map((finding) => (
                  <li key={finding.text} className={finding.level === "attention" ? "bad" : finding.level === "ok" ? "good" : "muted"}>
                    {finding.text}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </>
      )}
    </div>
  );
}
