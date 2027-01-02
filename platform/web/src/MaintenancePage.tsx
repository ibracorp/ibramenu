import { noteAddress, numberAt, parts } from "./address";
import { useCallback, useEffect, useState } from "react";
import { useCan } from "./Role";
import {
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
  type Protect,
  type StepName,
} from "./api";
import { Field, Form, ownZone, ZoneField } from "./Form";
import { formatTime } from "./format";
import { ReportPanel } from "./ReportPanel";
import { Question } from "./Question";
import { useOutcome } from "./Outcome";

const refreshEvery = 10_000; // milliseconds

const checkWords: Record<CheckName, [name: string, hint: string]> = {
  health: ["Health", "agent connected, disk space, failed services, pending reboot"],
  updates: ["Updates", "pending package updates, and how many are security updates"],
  docker: ["Docker", "containers that are unhealthy or keep restarting, and newer images"],
  proxmox: ["Proxmox", "offline nodes, storage that is nearly full, guests not covered by a backup job"],
};
const checkNames = Object.keys(checkWords) as CheckName[];
// A workflow follows its Linux servers, so it has no check of Proxmox.
const flowChecks = checkNames.filter((name) => name !== "proxmox");

type Kind = ScheduleRequest["kind"];

const stepWords: Record<StepName, [name: string, hint: string]> = {
  snapshot: ["Snapshot or backup", "takes a snapshot or a backup of each server in Proxmox before anything is changed"],
  patch: ["Install updates", "installs pending updates, one server at a time, and checks each one afterwards"],
  apps: ["Update apps", "updates the catalogue apps that have an update ready, and saves a restore point of each one first"],
  check: ["Check", "looks over every server at the end"],
};
// The order they always run in.
const stepNames = Object.keys(stepWords) as StepName[];
// What a new workflow starts with. App updates are added by choice.
const firstSteps = stepNames.filter((step) => step !== "apps");

const keepChoices: [count: number, words: string][] = [
  [1, "The latest one"],
  [2, "The latest 2"],
  [3, "The latest 3"],
  [5, "The latest 5"],
  [10, "The latest 10"],
  [0, "All of them (delete them yourself in Proxmox)"],
];

const protectWords: Record<Protect, [step: string, choice: string]> = {
  snapshot: ["Snapshot", "A snapshot"],
  either: ["Snapshot or backup", "A snapshot, or a backup where Proxmox can't take a snapshot"],
  backup: ["Backup", "A backup"],
};

const addWords: Record<Kind, string> = { check: "Add a scheduled check", patch: "Add a patch window", workflow: "Add a workflow" };

/** Shows the steps of a workflow as a chain that ends with its report. */
export function Chain({ steps, protect = "snapshot" }: { steps: StepName[]; protect?: Protect }) {
  return (
    <ol className="chain" aria-label="Steps">
      {stepNames
        .filter((step) => steps.includes(step))
        .map((step) => (
          <li key={step}>{step === "snapshot" ? protectWords[protect][0] : stepWords[step][0]}</li>
        ))}
      <li>Report</li>
    </ol>
  );
}

export const dayWords = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
// Shown from Monday, as most calendars do.
export const dayOrder = [1, 2, 3, 4, 5, 6, 0];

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

export { ownZone };

/** Says on which days a schedule runs, such as "Monday to Friday". */
export function daysText(days: number[]): string {
  const chosen = dayOrder.filter((day) => days.includes(day));
  if (chosen.length === 7) return "Every day";
  if (chosen.join() === "1,2,3,4,5") return "Monday to Friday";
  if (chosen.join() === "6,0") return "Saturday and Sunday";
  const names = chosen.map((day) => dayWords[day] ?? "");
  return names.length < 2 ? (names[0] ?? "") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

/** Joins names as a person would: "web", "web and media", "web, media and dns". */
const listed = (names: string[]) => (names.length < 2 ? (names[0] ?? "") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`);

/**
 * Warns, before anything runs, about servers that Proxmox can't take a
 * snapshot of: a workflow that snapshots first leaves them alone.
 */
export function NoSnapshot({ servers }: { servers: Maintenance["servers"] }) {
  const without = servers.filter((server) => server.noSnapshot);
  if (without.length === 0) return null;
  // The explanation differs between a container and a virtual machine.
  const reasons = [...new Set(without.map((server) => server.noSnapshot))];
  return (
    <div className="heads-up" role="note">
      <p>
        {listed(without.map((server) => server.name))} can&apos;t be snapshotted, so this workflow will skip {without.length === 1 ? "it" : "them"}{" "}
        and install nothing there.
      </p>
      {reasons.map((reason) => (
        <p key={reason}>{reason}</p>
      ))}
      <p>Or change this workflow to take a backup where Proxmox can&apos;t take a snapshot, under &quot;Before anything is changed&quot;.</p>
    </div>
  );
}

/** Says what a schedule looks at or installs, and where, in one line. */
export function scopeText(schedule: ScheduleRequest, servers: Maintenance["servers"]): string {
  if (schedule.kind === "workflow") {
    const steps = schedule.steps ?? [];
    const parts: string[] = [];
    const storage = schedule.backupStorage ?? "";
    if (steps.includes("snapshot")) {
      parts.push(
        schedule.protect === "backup"
          ? `backs up to ${storage} in Proxmox`
          : schedule.protect === "either"
            ? `takes a snapshot in Proxmox (or a backup to ${storage} where it can't)`
            : "takes a snapshot in Proxmox",
      );
    }
    if (steps.includes("patch")) parts.push(schedule.securityOnly ? "installs security updates" : "installs all pending updates");
    if (steps.includes("apps")) parts.push("updates apps");
    if (steps.includes("check")) parts.push(`checks ${schedule.checks.map((name) => checkWords[name]?.[0].toLowerCase() ?? name).join(", ")}`);
    const chain = parts.length < 2 ? (parts[0] ?? "") : `${parts.slice(0, -1).join(", ")}, then ${parts.at(-1)}`;
    const names = schedule.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "a server that was removed");
    const where = schedule.allServers ? "every Linux server" : names.join(", then ") || "no server";
    return `On ${where}: ${chain}`;
  }
  if (schedule.kind === "patch") {
    const what = schedule.securityOnly ? "security updates" : "all pending updates";
    if (schedule.allServers) return `Installs ${what} on every Linux server that allows changes, in alphabetical order`;
    const names = schedule.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "a server that was removed");
    return `Installs ${what} on ${names.join(", then ") || "no server"}`;
  }
  const what = schedule.checks.map((name) => checkWords[name]?.[0].toLowerCase() ?? name);
  const linux = schedule.checks.some((name) => name !== "proxmox");
  let where = "";
  if (linux && schedule.allServers) {
    where = " on every Linux server";
  } else if (linux) {
    const names = schedule.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "a server that was removed");
    where = ` on ${names.join(", ") || "no server"}`;
  }
  return `Checks ${what.join(", ")}${where}`;
}

export function MaintenancePage() {
  const can = useCan();
  const [data, setData] = useState<Maintenance>();
  const [problem, setProblem] = useState("");
  // A report has an address of its own, such as /maintenance/report/12.
  const [report, setReportShown] = useState<number | undefined>(() => {
    const path = window.location.pathname;
    return parts(path)[1] === "report" ? numberAt(path, 2) : undefined;
  });
  const setReport = (run?: number) => {
    setReportShown(run);
    noteAddress(run === undefined ? "/maintenance" : `/maintenance/report/${run}`);
  };
  const [adding, setAdding] = useState<Kind>();
  const added = useOutcome();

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
        A scheduled check looks over your servers at the times you choose and lists anything that needs attention. Checks are read-only: they never change a server. A patch window installs pending updates. A workflow chains steps on each server, such as a snapshot, then updates, then a check, and ends with one report. Patch windows and workflows stay off until you turn them on with your password.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {data ? `This may be out of date. ${problem}` : problem}
        </p>
      )}
      {!data && !problem && <p role="status" className="working">Loading…</p>}
      {data && (
        <>
          <div className="row section-head">
            <h2>Schedules</h2>
            {can.admin && (
              <div className="row">
                {(["check", "patch", "workflow"] as const).map((kind) => (
                  <button key={kind} type="button" aria-expanded={adding === kind} onClick={() => {
                      added.clear();
                      setAdding(adding === kind ? undefined : kind);
                    }}
                  >
                    {addWords[kind]}
                  </button>
                ))}
              </div>
            )}
          </div>
          {adding && (
            <ScheduleForm
              key={adding}
              kind={adding}
              servers={data.servers}
              storages={data.backupStorages ?? []}
              onSaved={async () => {
                const kind = adding;
                setAdding(undefined);
                await load();
                // The form has closed: this line says that it worked, where the form was.
                added.set({
                  state: "done",
                  text: kind === "check" ? "Added. It's in the list below." : "Added, turned off. Turn it on in the list below when you're ready.",
                });
              }}
            />
          )}
          {added.line}
          {data.schedules.length === 0 ? (
            <p className="empty">No schedule yet. {can.admin ? "Add one with the buttons above." : "An administrator can add one."}</p>
          ) : (
            <ul className="cards pair">
              {data.schedules.map((schedule) => (
                <ScheduleCard
                  key={schedule.id}
                  schedule={schedule}
                  servers={data.servers}
                  storages={data.backupStorages ?? []}
                  onChanged={load}
                  onReport={setReport}
                />
              ))}
            </ul>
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
                      <td>{run.startedBy === "schedule" ? "Automatic" : run.startedBy}</td>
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
          {shown && (
            <ReportPanel key={shown.id} run={shown} result={resultText} resultClass={stateClass} onClose={() => setReport(undefined)} />
          )}
        </>
      )}
    </>
  );
}

const hasReport = (run: ScheduleRun) => run.state === "ok" || run.state === "attention" || run.state === "failed";

const stateClass = (run: ScheduleRun) =>
  run.state === "ok" ? "good" : (run.state === "running" && !run.slow) || run.state === "skipped" ? "muted" : "bad";

/** Says how a run ended, in words. */
export function resultText(run: ScheduleRun): string {
  // A workflow says which step it is at.
  if (run.state === "running" && run.slow) return `Still running, far longer than it should.${run.detail ? ` ${run.detail}.` : ""} Nothing was stopped.`;
  if (run.state === "running" && run.kind === "workflow") return run.detail ? `${run.detail}…` : "Running now…";
  if (run.state === "running") return run.kind === "patch" ? "Installing updates now…" : runWords.running;
  if (run.state === "ok" || run.state === "attention") return run.detail ?? runWords[run.state];
  return run.detail ? `${runWords[run.state]}. ${run.detail}` : runWords[run.state];
}

interface CardProps {
  schedule: Schedule;
  servers: Maintenance["servers"];
  storages: string[];
  onChanged: () => Promise<void>;
  onReport: (run: number) => void;
}

function ScheduleCard({ schedule, servers, storages, onChanged, onReport }: CardProps) {
  const [changing, setChanging] = useState(false);
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [starting, setStarting] = useState(false);
  const saved = useOutcome();
  /** Opens one of the card's questions or its form and closes the others: a card asks one thing at a time. */
  const open = (which: "changing" | "asking" | "confirming" | "starting" | "") => {
    saved.clear();
    setChanging(which === "changing");
    setAsking(which === "asking");
    setConfirming(which === "confirming");
    setStarting(which === "starting");
  };
  // An operator runs a schedule now. When it runs by itself, and what it does, is for administrators.
  const can = useCan();
  const patch = schedule.kind === "patch";
  const flow = schedule.kind === "workflow";
  // What changes servers needs the password.
  const changes = patch || flow;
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
        {!changes && can.operate && (
          <button
            type="button"
            aria-label={`Run now: ${schedule.name}`}
            aria-disabled={running || busy}
            onClick={() => !running && void act(() => runSchedule(schedule.id))}
          >
            Run now
          </button>
        )}
        {flow && can.operate && (
          <button
            type="button"
            aria-label={`Run now: ${schedule.name}`}
            aria-disabled={running}
            aria-expanded={starting}
            onClick={() => !running && open(starting ? "" : "starting")}
          >
            Run now
          </button>
        )}
        {!can.admin ? null : changes && !schedule.enabled ? (
          <button type="button" aria-label={`Turn on ${schedule.name}`} aria-expanded={confirming} onClick={() => open(confirming ? "" : "confirming")}>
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
        {can.admin && (
          <>
            <button type="button" aria-label={`Change ${schedule.name}`} aria-expanded={changing} onClick={() => open(changing ? "" : "changing")}>
              Change
            </button>
            <button type="button" className="quiet" aria-label={`Remove ${schedule.name}`} onClick={() => open("asking")}>
              Remove
            </button>
          </>
        )}
      </div>
      {saved.line}
      {flow && <Chain steps={schedule.steps ?? []} protect={schedule.protect} />}
      {flow && schedule.steps?.includes("snapshot") && (schedule.protect ?? "snapshot") === "snapshot" && (
        <NoSnapshot servers={servers.filter((server) => schedule.allServers || schedule.servers.includes(server.id))} />
      )}
      <p>
        {scopeText(schedule, servers)}. {daysText(schedule.days)} at {schedule.time} ({schedule.zone})
        {patch && `, for up to ${windowText(schedule.windowMinutes ?? 0)}`}.
        {flow && schedule.steps?.includes("snapshot") && schedule.protect !== "backup" && (schedule.keepSnapshots ?? 0) > 0 && ` ${keepText(schedule.keepSnapshots ?? 0)}`}
        {flow && schedule.steps?.includes("snapshot") && (schedule.protect === "backup" || schedule.protect === "either") && " It never deletes a backup."}
      </p>
      {schedule.enabled && schedule.nextDue ? (
        <p className="good">On. Next run: {formatTime(schedule.nextDue)}, your local time.</p>
      ) : schedule.noServers ? (
        <p className="heads-up" role="note">
          Off. The servers chosen for it were removed from IBRAMENU, so it has nothing to run on.{can.admin && " Press Change to choose its servers, then turn it on again."}
        </p>
      ) : patch ? (
        <p className="muted">Off. Nothing is installed until you turn it on.</p>
      ) : (
        <p className="muted">Off. It only runs when you press Run now.</p>
      )}
      {starting && !running && (
        <div className="confirm ask">
          <p>
            Run {schedule.name} now? It starts right away and changes your servers. {scopeText(schedule, servers)}. A server whose snapshot or backup fails gets no updates. It never reboots a server.
          </p>
          <Form
            button="Yes, run it now"
            onSend={async (values) => {
              await runSchedule(schedule.id, String(values.get(`run-${schedule.id}`) ?? ""));
              setStarting(false);
              await onChanged();
            }}
            extra={
              <button type="button" onClick={() => setStarting(false)}>
                No, not now
              </button>
            }
          >
            <Field name={`run-${schedule.id}`} label="Confirm with your password" type="password" autoComplete="current-password" />
          </Form>
        </div>
      )}
      {confirming && !schedule.enabled && flow && (
        <div className="confirm ask">
          <p>
            Once it&apos;s on, {schedule.name} runs unattended. A server whose snapshot can&apos;t be taken gets no updates, and the others carry on. It never reboots or rolls back a server: the report names each snapshot, and you decide.{schedule.steps?.includes("apps") && " Apps with an update ready are updated one at a time, each with a restore point first."} Each server&apos;s own limit still applies.
          </p>
          <TurnOn schedule={schedule} onDone={() => setConfirming(false)} onChanged={onChanged} />
        </div>
      )}
      {confirming && !schedule.enabled && patch && (
        <div className="confirm ask">
          <p>
            Once it's on, {schedule.name} installs updates unattended, one server at a time. It stops at the first server that fails its check or when the window ends, and never reboots a server. Each server&apos;s own limit still applies.
          </p>
          <TurnOn schedule={schedule} onDone={() => setConfirming(false)} onChanged={onChanged} />
        </div>
      )}
      {last && (
        <p className={stateClass(last)}>
          Last run, {formatTime(last.startedAt)}: {resultText(last)}{" "}
          {hasReport(last) && (
            <button type="button" className="quiet" aria-label={`View report: last run of ${schedule.name}`} onClick={() => onReport(last.id)}>
              View report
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
        <Question
          title={`Remove the schedule ${schedule.name}?`}
          warning="Its results stay in the list below."
          yes="Yes, remove"
          danger
          cancel="No, keep it"
          onYes={() => void act(() => removeSchedule(schedule.id))}
          onCancel={() => setAsking(false)}
        />
      )}
      {changing && (
        <div className="confirm">
          <ScheduleForm
            kind={schedule.kind}
            schedule={schedule}
            servers={servers}
            storages={storages}
            onSaved={async () => {
              setChanging(false);
              await onChanged();
              saved.set({ state: "done", text: "Changes saved." });
            }}
          />
        </div>
      )}
    </li>
  );
}

/** Asks for the password before a patch window or a workflow is turned on. */
function TurnOn({ schedule, onDone, onChanged }: { schedule: Schedule; onDone: () => void; onChanged: () => Promise<void> }) {
  return (
    <Form
      button="Yes, turn it on"
      onSend={async (values) => {
        await switchSchedule(schedule.id, true, String(values.get(`turn-on-${schedule.id}`) ?? ""));
        onDone();
        await onChanged();
      }}
      extra={
        <button type="button" onClick={onDone}>
          No, leave it off
        </button>
      }
    >
      <Field name={`turn-on-${schedule.id}`} label="Confirm with your password" type="password" autoComplete="current-password" />
    </Form>
  );
}

/** Says how many of its snapshots a workflow keeps. */
export const keepText = (keep: number) =>
  keep === 1 ? "It keeps its latest snapshot of each server and deletes its older ones." : `It keeps its latest ${keep} snapshots of each server and deletes its older ones.`;

const toggled = <T,>(list: T[], item: T, on: boolean) => (on ? [...list.filter((other) => other !== item), item] : list.filter((other) => other !== item));

interface FormProps {
  kind: Kind;
  /** The schedule to change. Left out: a new one. */
  schedule?: Schedule;
  servers: Maintenance["servers"];
  /** The storage in Proxmox that can hold a workflow's backups. */
  storages: string[];
  onSaved: () => Promise<void>;
}

function ScheduleForm({ kind, schedule, servers, storages, onSaved }: FormProps) {
  const patch = kind === "patch";
  const flow = kind === "workflow";
  // What changes servers is always saved turned off.
  const changes = patch || flow;
  const fresh = (): ScheduleRequest => ({
    name: schedule?.name ?? "",
    kind,
    enabled: changes ? false : (schedule?.enabled ?? true),
    days: schedule?.days ?? (changes ? [0] : [0, 1, 2, 3, 4, 5, 6]),
    time: schedule?.time ?? (changes ? "03:00" : "06:00"),
    zone: schedule?.zone ?? ownZone(),
    checks: patch ? [] : (schedule?.checks ?? (flow ? flowChecks : checkNames)),
    windowMinutes: patch ? (schedule?.windowMinutes ?? 120) : undefined,
    securityOnly: changes ? (schedule?.securityOnly ?? true) : undefined,
    steps: flow ? (schedule?.steps ?? firstSteps) : undefined,
    keepSnapshots: flow ? (schedule?.keepSnapshots ?? 2) : undefined,
    protect: flow ? (schedule?.protect ?? "snapshot") : undefined,
    backupStorage: flow ? (schedule?.backupStorage ?? "") : undefined,
    allServers: schedule?.allServers ?? true,
    // A server that was removed is not kept.
    servers: (schedule?.servers ?? []).filter((id) => servers.some((server) => server.id === id)),
  });
  const [values, setValues] = useState(fresh);
  const set = (change: Partial<ScheduleRequest>) => setValues((old) => ({ ...old, ...change }));
  // Each field needs a name of its own, because several forms can be open.
  const field = (name: string) => `schedule-${schedule?.id ?? "new"}-${name}`;
  const linux = changes || values.checks.some((name) => name !== "proxmox");
  const order = values.servers.map((id) => servers.find((server) => server.id === id)?.name ?? "").join(", then ");
  const has = (step: StepName) => flow && (values.steps ?? []).includes(step);
  // Whether it installs updates, and so needs servers that allow changes.
  const installs = patch || has("patch");
  const protect = values.protect ?? "snapshot";
  const backsUp = has("snapshot") && protect !== "snapshot";
  // A storage that was chosen earlier stays on the list while Proxmox doesn't name it.
  const storageChoices = [...new Set([...(values.backupStorage ? [values.backupStorage] : []), ...storages])];

  async function send() {
    const request = { ...values, servers: values.allServers ? [] : values.servers };
    if (flow) {
      // What a step that was left out would need is not sent.
      request.checks = has("check") ? values.checks : [];
      request.securityOnly = has("patch") ? values.securityOnly : false;
      request.keepSnapshots = has("snapshot") && protect !== "backup" ? values.keepSnapshots : 0;
      request.protect = has("snapshot") ? protect : undefined;
      // The first storage is the one the list shows as chosen.
      request.backupStorage = backsUp ? values.backupStorage || storageChoices[0] || "" : undefined;
    }
    await saveSchedule(request, schedule?.id);
    if (!schedule) setValues(fresh());
    await onSaved();
  }

  return (
    <Form button={schedule ? "Save changes" : flow ? "Add workflow" : patch ? "Add patch window" : "Add schedule"} onSend={send}>
      {flow && (
        <p>
          A workflow goes through its steps on each server, always in the order below, and ends with one report. A server whose snapshot can&apos;t be taken gets no updates, and the other servers carry on. It never reboots a server and never rolls one back: the report names each snapshot, so you can roll back on the Proxmox page if you need to. An app update saves a restore point first, so you can undo it on the Apps page.{" "}
          {schedule?.enabled ? "Saving a change turns this workflow off, so you can review it before turning it back on." : "It's saved turned off, and you can run it by hand at any time."}
        </p>
      )}
      {patch && (
        <p>
          A patch window installs the updates that are pending when it starts, one server at a time. Each server is checked after its updates, and the window stops at the first one that fails. It never reboots a server: the result tells you which ones need a reboot.{" "}
          {schedule?.enabled
            ? "Saving a change turns this window off, so you can review it before turning it back on."
            : "It's saved turned off."}
        </p>
      )}
      <Field
        name={field("name")}
        label="Name"
        value={values.name}
        maxLength={60}
        autoComplete="off"
        onChange={(event) => set({ name: event.target.value })}
        hint={
          schedule
            ? undefined
            : flow
              ? "Such as “Safe Sunday updates”."
              : patch
                ? "Such as “Sunday night security updates”."
                : "Such as “Daily health check” or “Weekly update report”."
        }
      />
      {flow && (
        <div className="field" role="group" aria-labelledby={field("steps")}>
          <label id={field("steps")}>Steps</label>
          {stepNames.map((step) => (
            <label key={step}>
              <input
                type="checkbox"
                checked={has(step)}
                onChange={(event) => set({ steps: stepNames.filter((other) => (other === step ? event.target.checked : has(other))) })}
              />{" "}
              {stepWords[step][0]} <span className="muted">({stepWords[step][1]})</span>
            </label>
          ))}
          <p className="muted">Choose at least two, or only Update apps. They always run in this order, and the report comes last.</p>
          <Chain steps={values.steps ?? []} protect={protect} />
        </div>
      )}
      {has("snapshot") && (
        <div className="field">
          <label htmlFor={field("protect")}>Before anything is changed, take</label>
          <select
            id={field("protect")}
            value={protect}
            aria-describedby={field("protect-hint")}
            onChange={(event) => set({ protect: event.target.value as Protect })}
          >
            {(Object.keys(protectWords) as Protect[]).map((name) => (
              <option key={name} value={name}>
                {protectWords[name][1]}
              </option>
            ))}
          </select>
          <p id={field("protect-hint")} className="muted">
            A snapshot takes seconds, but Proxmox can only take one on storage that supports it. A backup works on any guest: it&apos;s a full copy on
            backup storage, such as a Proxmox Backup Server, and takes much longer. Either way, a server whose snapshot or backup fails gets no updates.
          </p>
        </div>
      )}
      {backsUp && (
        <div className="field">
          <label htmlFor={field("storage")}>Storage for the backups</label>
          {storageChoices.length === 0 ? (
            <p className="bad">No connected Proxmox server has storage that allows backups right now. Add one in Proxmox under Datacenter, Storage.</p>
          ) : (
            <select
              id={field("storage")}
              value={values.backupStorage || storageChoices[0]}
              aria-describedby={field("storage-hint")}
              onChange={(event) => set({ backupStorage: event.target.value })}
            >
              {storageChoices.map((name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
            </select>
          )}
          <p id={field("storage-hint")} className="muted">
            The guest keeps running during its backup. A container that can&apos;t be snapshotted is paused for a moment while Proxmox copies it. Bind
            mounts are never part of a container&apos;s backup. The Proxmox token for actions needs the VM.Backup privilege, which &quot;Control
            guests&quot; includes.
          </p>
          <p className="muted">
            IBRAMENU never deletes a backup, so every run adds one for each server. Make sure a backup job in Proxmox, or a prune job on your Proxmox
            Backup Server, clears out old ones on this storage.
          </p>
        </div>
      )}
      {has("snapshot") && protect !== "backup" && (
        <div className="field">
          <label htmlFor={field("keep")}>Snapshots to keep</label>
          <select
            id={field("keep")}
            value={values.keepSnapshots ?? 2}
            aria-describedby={field("keep-hint")}
            onChange={(event) => set({ keepSnapshots: Number(event.target.value) })}
          >
            {keepChoices.map(([count, words]) => (
              <option key={count} value={count}>
                {words}
              </option>
            ))}
          </select>
          <p id={field("keep-hint")} className="muted">
            Snapshots take up space as a server changes, so the workflow deletes its own older ones on each server. It never touches a snapshot it didn&apos;t take. A snapshot is taken without the memory of a running virtual machine, like the ones on the Proxmox page.
          </p>
        </div>
      )}
      {(kind === "check" || has("check")) && (
        <div className="field" role="group" aria-labelledby={field("checks")}>
          <label id={field("checks")}>What to check</label>
          {(flow ? flowChecks : checkNames).map((name) => (
            <label key={name}>
              <input
                type="checkbox"
                checked={values.checks.includes(name)}
                onChange={(event) =>
                  set({ checks: (flow ? flowChecks : checkNames).filter((other) => (other === name ? event.target.checked : values.checks.includes(other))) })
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
            Linux server{installs && " that allows changes to its system"}, including any you add later
            {installs && ", in alphabetical order"}
          </label>
          {!values.allServers &&
            (servers.length === 0 ? (
              <p className="muted">No Linux servers added yet.</p>
            ) : (
              servers.map((server) => (
                <label key={server.id}>
                  <input
                    type="checkbox"
                    checked={values.servers.includes(server.id)}
                    onChange={(event) => set({ servers: toggled(values.servers, server.id, event.target.checked) })}
                  />{" "}
                  {server.name}
                  {installs && !server.canPatch && <span className="muted"> (system access is read-only right now)</span>}
                  {has("snapshot") && !server.guest && (
                    <span className="muted"> (not a guest on a connected Proxmox server, so it can&apos;t be snapshotted and is skipped)</span>
                  )}
                  {has("snapshot") && protect !== "backup" && server.noSnapshot && (
                    <span className="muted"> (Proxmox can&apos;t snapshot it, so it&apos;s {protect === "either" ? "backed up instead" : "skipped"})</span>
                  )}
                </label>
              ))
            ))}
          {installs && !values.allServers && values.servers.length > 1 && (
            <p className="muted">They're patched in the order you ticked them: {order}. Put the least important one first.</p>
          )}
          {has("snapshot") && protect === "snapshot" && <NoSnapshot servers={servers.filter((server) => values.allServers || values.servers.includes(server.id))} />}
          {has("snapshot") && values.allServers && servers.some((server) => !server.guest) && (
            <p className="muted">
              Not a guest on a connected Proxmox server, so skipped: {servers.filter((server) => !server.guest).map((server) => server.name).join(", ")}.
            </p>
          )}
        </div>
      )}
      {installs && (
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
      <ZoneField
        name={field("zone")}
        value={values.zone}
        onChange={(zone) => set({ zone })}
        hint="The time above is in this time zone, whatever the clock on the IBRAMENU server says."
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
            No server is started after the window ends, but one already being patched finishes. If IBRAMENU isn't running during the window, nothing is installed until the next one.
          </p>
        </div>
      ) : flow ? (
        <p className="muted">
          If IBRAMENU isn&apos;t running at that time, the workflow still starts up to an hour late. After that, it waits for the next day you chose.
        </p>
      ) : (
        <label>
          <input type="checkbox" checked={values.enabled} onChange={(event) => set({ enabled: event.target.checked })} /> On: run automatically at these times
        </label>
      )}
    </Form>
  );
}
