import { noteAddress, parts } from "./address";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { getScheduleRun, type Finding, type Report, type ScheduleRun } from "./api";
import { formatTime } from "./format";
import { writePdf, type PdfLine } from "./pdf";

type System = Report["systems"][number];
type View = "attention" | "servers" | "checks";

const kindWords: Record<System["kind"], string> = { linux: "Linux server", proxmox: "Proxmox" };
const levelWords: Record<Finding["level"], string> = { attention: "Needs attention", info: "Info", ok: "OK" };
const levelClass: Record<Finding["level"], string> = { attention: "bad", info: "muted", ok: "good" };
const checkWords: Record<Finding["check"], string> = {
  // In the order a workflow goes through them.
  snapshot: "Snapshots and backups",
  patch: "Updates installed",
  health: "Health",
  updates: "Updates",
  docker: "Docker",
  proxmox: "Proxmox",
};
const checkOrder = Object.keys(checkWords) as Finding["check"][];
const levelOrder: Finding["level"][] = ["attention", "info", "ok"];

const count = (system: System, level: Finding["level"]) => system.findings.filter((finding) => finding.level === level).length;
const key = (system: System) => `${system.kind} ${system.name}`;
const plural = (number: number, one: string, many: string) => `${number} ${number === 1 ? one : many}`;

/** The servers with the most to look at come first, then by name. */
function sorted(systems: System[]): System[] {
  return [...systems].sort(
    (a, b) => count(b, "attention") - count(a, "attention") || count(b, "info") - count(a, "info") || a.name.localeCompare(b.name),
  );
}

/** Keeps the servers whose name, or one of whose findings, holds the words that were typed. */
function matching(systems: System[], words: string): System[] {
  const wanted = words.trim().toLowerCase();
  if (!wanted) return systems;
  return systems
    .map((system) =>
      system.name.toLowerCase().includes(wanted)
        ? system
        : { ...system, findings: system.findings.filter((finding) => finding.text.toLowerCase().includes(wanted)) },
    )
    .filter((system) => system.findings.length > 0);
}

/** A spreadsheet must not read a cell as a formula, whatever a server is called. */
function cell(text: string): string {
  const safe = /^[=+\-@\t\r]/.test(text) ? `'${text}` : text;
  return `"${safe.replaceAll('"', '""')}"`;
}

/** The report as a table for a spreadsheet: one line for each finding. */
export function reportCsv(run: ScheduleRun): string {
  const lines = [["Server", "Kind", "Result", "Check", "Finding"].map(cell).join(",")];
  for (const system of sorted(run.report?.systems ?? [])) {
    for (const level of levelOrder) {
      for (const finding of system.findings.filter((one) => one.level === level)) {
        lines.push([system.name, kindWords[system.kind], levelWords[level], checkWords[finding.check], finding.text].map(cell).join(","));
      }
    }
  }
  return lines.join("\r\n") + "\r\n";
}

/** The report as plain text that reads well in a note, a ticket or a message. */
export function reportText(run: ScheduleRun, result: string): string {
  const systems = sorted(run.report?.systems ?? []);
  const lines = [`# ${run.scheduleName}, ${formatTime(run.startedAt)}`, "", result, ""];
  const troubled = systems.filter((system) => count(system, "attention") > 0);
  if (troubled.length > 0) {
    lines.push("## Needs attention", "");
    for (const system of troubled) {
      for (const finding of system.findings.filter((one) => one.level === "attention")) lines.push(`- ${system.name}: ${finding.text}`);
    }
    lines.push("");
  }
  lines.push("## Server by server", "");
  for (const system of systems) {
    lines.push(`### ${system.name} (${kindWords[system.kind]})`, "");
    for (const level of levelOrder) {
      for (const finding of system.findings.filter((one) => one.level === level)) lines.push(`- ${levelWords[level]}: ${finding.text}`);
    }
    lines.push("");
  }
  return lines.join("\n");
}

const levelColor: Record<Finding["level"], [number, number, number]> = {
  attention: [0.7, 0.15, 0.12],
  info: [0.35, 0.35, 0.35],
  ok: [0.08, 0.5, 0.24],
};

/** The report as the lines of a PDF: the numbers, then what needs attention, then every server. */
export function reportLines(run: ScheduleRun, result: string): PdfLine[] {
  const systems = sorted(run.report?.systems ?? []);
  const troubled = systems.filter((system) => count(system, "attention") > 0);
  const noted = systems.filter((system) => count(system, "attention") === 0 && count(system, "info") > 0);
  const lines: PdfLine[] = [
    { text: run.scheduleName, size: 18, bold: true },
    { text: formatTime(run.startedAt), color: [0.35, 0.35, 0.35] },
    { text: result, size: 11, above: 8 },
    {
      text: `Servers checked: ${systems.length}    Need attention: ${troubled.length}    With notes: ${noted.length}    OK: ${systems.length - troubled.length - noted.length}`,
      above: 4,
    },
  ];
  if (troubled.length > 0) {
    lines.push({ text: "Needs attention", size: 13, bold: true, above: 16 });
    for (const system of troubled) {
      lines.push({ text: `${system.name} (${kindWords[system.kind]})`, bold: true, above: 6 });
      for (const finding of system.findings.filter((one) => one.level === "attention")) {
        lines.push({ text: `• ${finding.text}`, indent: 12, color: levelColor.attention });
      }
    }
  }
  lines.push({ text: "Server by server", size: 13, bold: true, above: 16 });
  for (const system of systems) {
    lines.push({ text: `${system.name} (${kindWords[system.kind]})`, bold: true, above: 6 });
    for (const level of levelOrder) {
      for (const finding of system.findings.filter((one) => one.level === level)) {
        lines.push({ text: `${levelWords[level]}: ${finding.text}`, indent: 12, color: levelColor[level] });
      }
    }
  }
  return lines;
}

/** Hands a file to the browser to save. Nothing is sent anywhere. */
function download(name: string, type: string, content: BlobPart) {
  const address = URL.createObjectURL(new Blob([content], { type }));
  const link = document.createElement("a");
  link.href = address;
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(address);
}

/** A name for the saved file, such as "nightly-check-2026-12-28". */
function fileName(run: ScheduleRun): string {
  const name = run.scheduleName.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "") || "report";
  const day = new Date(run.startedAt * 1000);
  const two = (number: number) => String(number).padStart(2, "0");
  return `${name}-${day.getFullYear()}-${two(day.getMonth() + 1)}-${two(day.getDate())}`;
}

function Findings({ findings, server }: { findings: Finding[]; server?: (finding: Finding) => string }) {
  return (
    <ul className="findings">
      {levelOrder.flatMap((level) =>
        findings
          .filter((finding) => finding.level === level)
          .map((finding) => (
            <li key={`${server?.(finding) ?? ""} ${finding.check} ${finding.text}`} className={levelClass[level]}>
              <span className="hidden">{levelWords[level]}: </span>
              {server && <strong>{server(finding)}: </strong>}
              {finding.text}
            </li>
          )),
      )}
    </ul>
  );
}

/** What a server has to show, as short marks beside its name. */
function Marks({ system }: { system: System }) {
  const attention = count(system, "attention");
  const notes = count(system, "info");
  return (
    <span className="notes">
      {attention > 0 && <span className="note bad">{plural(attention, "issue", "issues")}</span>}
      {notes > 0 && <span className="note muted">{plural(notes, "note", "notes")}</span>}
      {attention === 0 && notes === 0 && <span className="note good">OK</span>}
    </span>
  );
}

/** One Export button that opens the kinds of file to choose from. */
function ExportMenu({ choices }: { choices: [label: string, save: () => void][] }) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);

  // A press anywhere else, or Escape, closes the list.
  useEffect(() => {
    if (!open) return;
    const outside = (event: MouseEvent) => {
      if (!box.current?.contains(event.target as Node)) setOpen(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", outside);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("mousedown", outside);
      document.removeEventListener("keydown", escape);
    };
  }, [open]);

  return (
    <div className="menu" ref={box}>
      <button type="button" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        Export
      </button>
      {open && (
        <ul role="menu" aria-label="Export this report as">
          {choices.map(([label, save]) => (
            <li key={label} role="none">
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  setOpen(false);
                  save();
                }}
              >
                {label}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

interface Props {
  run: ScheduleRun;
  /** How the run ended, in words. */
  result: (run: ScheduleRun) => string;
  resultClass: (run: ScheduleRun) => string;
  onClose: () => void;
}

/** Shows what one check found: a summary, then a choice of views, and a way to save it. */
export function ReportPanel({ run, result, resultClass, onClose }: Props) {
  const [full, setFull] = useState<ScheduleRun>();
  const [problem, setProblem] = useState("");
  // The view is part of the report's address, such as /maintenance/report/12/servers.
  const [chosen, setChosenView] = useState<View | undefined>(() => {
    const [, , number, view] = parts(window.location.pathname);
    return number === String(run.id) && (view === "attention" || view === "servers" || view === "checks") ? view : undefined;
  });
  const setChosen = (view: View) => {
    setChosenView(view);
    noteAddress(`/maintenance/report/${run.id}/${view}`);
  };
  const [words, setWords] = useState("");
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const panel = useRef<HTMLDivElement>(null);
  const id = useId();

  // The report opens below the list, which can be far from the button that asked for it.
  // Newer browsers answer scrollIntoView with a promise, which must not be handed to React as a clean-up.
  useEffect(() => {
    void panel.current?.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
  }, [full]);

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

  const all = useMemo(() => sorted(full?.report?.systems ?? []), [full]);
  const troubled = all.filter((system) => count(system, "attention") > 0);
  const noted = all.filter((system) => count(system, "attention") === 0 && count(system, "info") > 0);
  const fine = all.length - troubled.length - noted.length;
  const checks = checkOrder.filter((check) => all.some((system) => system.findings.some((finding) => finding.check === check)));
  // With nothing to look at, the first view would be empty.
  const view = chosen ?? (troubled.length > 0 ? "attention" : "servers");
  const shown = matching(all, words);

  const toggle = (name: string) =>
    setOpen((before) => {
      const next = new Set(before);
      if (!next.delete(name)) next.add(name);
      return next;
    });
  const allOpen = shown.length > 0 && shown.every((system) => open.has(key(system)));

  const views: [View, string][] = [
    ["attention", `Needs attention (${troubled.length})`],
    ["servers", `By server (${all.length})`],
  ];
  if (checks.length > 1) views.push(["checks", "By check"]);

  return (
    <div className="confirm report" role="group" aria-label="Report" ref={panel}>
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
          <p className={resultClass(full)}>{result(full)}</p>
          {all.length > 0 && (
            <>
              <dl className="tiles">
                <div>
                  <dt>Servers checked</dt>
                  <dd>{all.length}</dd>
                </div>
                <div>
                  <dt>Need attention</dt>
                  <dd className={troubled.length > 0 ? "bad" : undefined}>{troubled.length}</dd>
                </div>
                <div>
                  <dt>With notes</dt>
                  <dd>{noted.length}</dd>
                </div>
                <div>
                  <dt>OK</dt>
                  <dd className={fine > 0 && fine === all.length ? "good" : undefined}>{fine}</dd>
                </div>
              </dl>

              <div className="row tools">
                <div className="views" role="group" aria-label="View">
                  {views.map(([name, label]) => (
                    <button key={name} type="button" aria-pressed={view === name} onClick={() => setChosen(name)}>
                      {label}
                    </button>
                  ))}
                </div>
                <div className="grow">
                  <label className="hidden" htmlFor={id}>
                    Search this report
                  </label>
                  <input
                    id={id}
                    type="search"
                    placeholder="Server or keyword"
                    value={words}
                    onChange={(event) => setWords(event.target.value)}
                  />
                </div>
                <ExportMenu
                  choices={[
                    ["Spreadsheet (CSV)", () => download(`${fileName(full)}.csv`, "text/csv;charset=utf-8", "\uFEFF" + reportCsv(full))],
                    ["Text (Markdown)", () => download(`${fileName(full)}.md`, "text/markdown;charset=utf-8", reportText(full, result(full)))],
                    [
                      "PDF",
                      () =>
                        download(
                          `${fileName(full)}.pdf`,
                          "application/pdf",
                          writePdf(`${full.scheduleName}, ${formatTime(full.startedAt)}`, reportLines(full, result(full)), "IBRAMENU report") as BlobPart,
                        ),
                    ],
                  ]}
                />
              </div>

              {words.trim() && shown.length === 0 && <p className="empty">Nothing in this report matches “{words.trim()}”.</p>}

              {view === "attention" &&
                (troubled.length === 0 ? (
                  <p className="good">Nothing needs attention.</p>
                ) : (
                  <ul className="servers pairs">
                    {shown
                      .filter((system) => count(system, "attention") > 0)
                      .map((system) => (
                        <li key={key(system)}>
                          <p className="server">
                            <strong>{system.name}</strong> <span className="muted">{kindWords[system.kind]}</span>
                          </p>
                          <Findings findings={system.findings.filter((finding) => finding.level === "attention")} />
                        </li>
                      ))}
                  </ul>
                ))}

              {view === "servers" && shown.length > 0 && (
                <>
                  <p>
                    <button
                      type="button"
                      className="quiet"
                      onClick={() => setOpen(allOpen ? new Set() : new Set(shown.map(key)))}
                    >
                      {allOpen ? "Collapse all" : "Expand all"}
                    </button>
                  </p>
                  <ul className="servers">
                    {shown.map((system) => {
                      const isOpen = open.has(key(system));
                      return (
                        <li key={key(system)}>
                          <button type="button" className="server" aria-expanded={isOpen} onClick={() => toggle(key(system))}>
                            <span>
                              <strong>{system.name}</strong> <span className="muted">{kindWords[system.kind]}</span>
                            </span>
                            <Marks system={system} />
                          </button>
                          {isOpen && <Findings findings={system.findings} />}
                        </li>
                      );
                    })}
                  </ul>
                </>
              )}

              {view === "checks" &&
                checks.map((check) => {
                  const lines = shown.flatMap((system) =>
                    system.findings.filter((finding) => finding.check === check).map((finding) => ({ system, finding })),
                  );
                  if (lines.length === 0) return null;
                  const names = new Map(lines.map((line) => [line.finding, line.system.name]));
                  const rest = lines.filter((line) => line.finding.level !== "ok");
                  // A server is fine for this check when nothing of it needs a look or a note.
                  const good = [...new Set(lines.map((line) => line.system.name))].filter(
                    (name) => !rest.some((line) => line.system.name === name),
                  );
                  return (
                    <div key={check} className="check">
                      <h3>{checkWords[check]}</h3>
                      {rest.length > 0 && <Findings findings={rest.map((line) => line.finding)} server={(finding) => names.get(finding) ?? ""} />}
                      {good.length > 0 && (
                        <p className="good">
                          OK on {plural(good.length, "server", "servers")}: {good.join(", ")}.
                        </p>
                      )}
                    </div>
                  );
                })}
            </>
          )}
        </>
      )}
    </div>
  );
}
