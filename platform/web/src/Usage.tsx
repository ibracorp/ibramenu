import { useEffect, useId, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";
import { getHostUsage, getProxmoxUsage, type Guest, type UsageHistory, type UsageHours, type UsageSeries, type UsageSubject } from "./api";
import { formatPart } from "./format";

const refreshEvery = 5 * 60_000; // milliseconds: as often as usage is recorded

/** One kind of value that a graph shows. */
interface Metric {
  /** Where the value is in a point. */
  column: 1 | 2 | 3;
  title: string;
  /** Writes a value for people. */
  format: (value: number) => string;
  /** The top of the graph is at least this. */
  top: number;
}

const percent = (value: number) => formatPart(Math.min(value, 1));
const cpu: Metric = { column: 1, title: "CPU", format: percent, top: 1 };
const memory: Metric = { column: 2, title: "Memory", format: percent, top: 1 };
const disk: Metric = { column: 3, title: "Disk", format: percent, top: 1 };
const storageUse: Metric = { ...disk, title: "In use" };
const load: Metric = { column: 1, title: "Load per CPU", format: (value) => value.toFixed(2), top: 1 };

// The drawing is as wide as the space it gets, in CSS pixels, so its text
// stays the same size on a phone and on a wide screen.
const height = 150;
const narrow = 360; // until the space is known

type Dot = { at: number; value: number };

/** Lines for the hours of a day, or for the days of a week, in the person's own time zone. */
export function timeMarks(from: number, to: number): { at: number; label: string }[] {
  const week = to - from > 36 * 3600;
  const marks = [];
  const start = new Date(from * 1000);
  if (week) start.setHours(0, 0, 0, 0);
  else start.setHours(Math.floor(start.getHours() / 6) * 6, 0, 0, 0);
  for (const day = start; day.getTime() / 1000 <= to; week ? day.setDate(day.getDate() + 1) : day.setHours(day.getHours() + 6)) {
    const at = day.getTime() / 1000;
    if (at < from) continue;
    marks.push({
      at,
      label: week
        ? day.toLocaleDateString(undefined, { weekday: "short" })
        : day.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" }),
    });
  }
  return marks;
}

/** Writes the moment of a point, as short as the range allows. */
function formatMoment(at: number, week: boolean): string {
  return new Date(at * 1000).toLocaleString(
    undefined,
    week ? { weekday: "short", hour: "2-digit", minute: "2-digit" } : { hour: "2-digit", minute: "2-digit" },
  );
}

/** The top of a graph: all of it, or the next round number above the highest value. */
function topFor(highest: number, least: number): number {
  for (const top of [least, 1.5, 2, 3, 4, 5, 10, 20, 50, 100]) {
    if (top >= least && highest <= top) return top;
  }
  return 100;
}

interface ChartProps {
  /** Whose values these are, for people who can't see the drawing. */
  name: string;
  metric: Metric;
  dots: Dot[];
  history: UsageHistory;
}

/** One graph: a line over time, with the value under the pointer. */
export function UsageChart({ name, metric, dots, history }: ChartProps) {
  const [chosen, setChosen] = useState<number>();
  const [width, setWidth] = useState(narrow);
  const drawing = useRef<SVGSVGElement>(null);
  useEffect(() => {
    const svg = drawing.current;
    if (!svg || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => entry && entry.contentRect.width > 0 && setWidth(Math.round(entry.contentRect.width)));
    observer.observe(svg);
    return () => observer.disconnect();
  }, []);
  const plot = { left: 40, right: width - 8, top: 10, bottom: height - 24 };
  const { from, to, step } = history;
  const week = to - from > 36 * 3600;
  const values = dots.map((dot) => dot.value);
  const highest = Math.max(...values);
  const average = values.reduce((sum, value) => sum + value, 0) / values.length;
  const top = topFor(highest, metric.top);
  const x = (at: number) => plot.left + ((at - from) / (to - from)) * (plot.right - plot.left);
  const y = (value: number) => plot.bottom - (Math.min(value, top) / top) * (plot.bottom - plot.top);

  // A line for each stretch without a gap, and the area under it.
  const stretches: Dot[][] = [];
  dots.forEach((dot, i) => {
    if (i === 0 || dot.at - dots[i - 1]!.at > step * 1.5) stretches.push([]);
    stretches.at(-1)!.push(dot);
  });
  const line = (stretch: Dot[]) => stretch.map((dot, i) => `${i ? "L" : "M"}${x(dot.at).toFixed(1)} ${y(dot.value).toFixed(1)}`).join(" ");
  const area = (stretch: Dot[]) =>
    `${line(stretch)} L${x(stretch.at(-1)!.at).toFixed(1)} ${plot.bottom} L${x(stretch[0]!.at).toFixed(1)} ${plot.bottom} Z`;

  // A label is left out where it would be cut off at an edge or run into the one before it.
  let free = plot.left + 16;
  const marks = timeMarks(from, to).map((mark) => {
    const room = (week ? 34 : 68) / 2;
    const labelled = x(mark.at) - room >= free - 16 && x(mark.at) + room <= width;
    if (labelled) free = x(mark.at) + room + 22;
    return { ...mark, labelled };
  });

  const last = dots.at(-1)!;
  const shown = chosen === undefined ? undefined : dots[chosen];
  const period = week ? "the last 7 days" : "the last 24 hours";

  function point(event: PointerEvent<SVGSVGElement>) {
    const box = event.currentTarget.getBoundingClientRect();
    const at = from + (((event.clientX - box.left) / box.width) * width - plot.left) / (plot.right - plot.left) * (to - from);
    let nearest = 0;
    dots.forEach((dot, i) => {
      if (Math.abs(dot.at - at) < Math.abs(dots[nearest]!.at - at)) nearest = i;
    });
    setChosen(nearest);
  }

  function move(event: KeyboardEvent<SVGSVGElement>) {
    const by = event.key === "ArrowLeft" ? -1 : event.key === "ArrowRight" ? 1 : 0;
    if (!by) return;
    event.preventDefault();
    setChosen((now) => Math.min(Math.max((now ?? dots.length - 1) + by, 0), dots.length - 1));
  }

  return (
    <figure className="chart">
      <figcaption>
        <strong>{metric.title}</strong>
        <span className="reading">
          {shown ? (
            <>
              <span className="muted">{formatMoment(shown.at, week)}</span> {metric.format(shown.value)}
            </>
          ) : (
            <>
              <span className="muted">Latest</span> {metric.format(last.value)}
            </>
          )}
        </span>
      </figcaption>
      <svg
        ref={drawing}
        viewBox={`0 0 ${width} ${height}`}
        role="img"
        tabIndex={0}
        aria-label={`${metric.title} of ${name} over ${period}: latest ${metric.format(last.value)}, average ${metric.format(average)}, peak ${metric.format(highest)}. Use the left and right arrow keys to read a moment.`}
        onPointerMove={point}
        onPointerDown={point}
        onPointerLeave={() => setChosen(undefined)}
        onBlur={() => setChosen(undefined)}
        onKeyDown={move}
      >
        {[0, 0.5, 1].map((share) => (
          <g key={share}>
            <line className="grid" x1={plot.left} x2={plot.right} y1={y(top * share)} y2={y(top * share)} />
            <text className="scale" x={plot.left - 6} y={y(top * share) + 4} textAnchor="end">
              {metric.format === percent ? `${Math.round(top * share * 100)}%` : String(top * share)}
            </text>
          </g>
        ))}
        {marks.map((mark) => (
          <g key={mark.at}>
            <line className="grid" x1={x(mark.at)} x2={x(mark.at)} y1={plot.top} y2={plot.bottom + 4} />
            {mark.labelled && (
              <text className="scale" x={x(mark.at)} y={height - 6} textAnchor="middle">
                {mark.label}
              </text>
            )}
          </g>
        ))}
        {stretches.map((stretch) => (
          <g key={stretch[0]!.at}>
            <path className="area" d={area(stretch)} />
            {stretch.length > 1 ? (
              <path className="line" d={line(stretch)} />
            ) : (
              <circle className="lone" cx={x(stretch[0]!.at)} cy={y(stretch[0]!.value)} r="2" />
            )}
          </g>
        ))}
        {shown && (
          <>
            <line className="cross" x1={x(shown.at)} x2={x(shown.at)} y1={plot.top} y2={plot.bottom} />
            <circle className="mark" cx={x(shown.at)} cy={y(shown.value)} r="4.5" />
          </>
        )}
      </svg>
      <p className="muted">
        Average {metric.format(average)}, peak {metric.format(highest)}
      </p>
    </figure>
  );
}

interface GraphsProps {
  /** Reads the history. It changes when something else is to be shown. */
  load: (hours: UsageHours, signal: AbortSignal) => Promise<UsageHistory>;
  metrics: Metric[];
  /** What to call the graphs, for people who can't see them. */
  label: string;
  /** Said when nothing was recorded, after the reason that applies to everything. */
  whyEmpty: string;
  /** Explains a graph, under the graphs. */
  note?: string;
  /** Goes beside the choice of a day or a week. */
  children?: ReactNode;
  onClose: () => void;
}

/** A panel of graphs with a choice between a day and a week. */
function UsageGraphs({ load, metrics, label, whyEmpty, note, children, onClose }: GraphsProps) {
  const [hours, setHours] = useState<UsageHours>(24);
  const [history, setHistory] = useState<UsageHistory>();
  const [problem, setProblem] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    async function read() {
      try {
        const next = await load(hours, controller.signal);
        if (controller.signal.aborted) return;
        setHistory(next);
        setProblem("");
      } catch (error) {
        if (!controller.signal.aborted) setProblem((error as Error).message);
      }
    }
    setHistory(undefined);
    void read();
    const timer = setInterval(() => void read(), refreshEvery);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  }, [load, hours]);

  // Only the graphs that have something to show.
  const groups = (history?.series ?? [])
    .map((series) => ({
      series,
      charts: metrics
        .map((metric) => ({
          metric,
          dots: series.points.flatMap((point) => {
            const value = point[metric.column];
            return value === null ? [] : [{ at: point[0], value }];
          }),
        }))
        .filter((chart) => chart.dots.length > 0),
    }))
    .filter((group) => group.charts.length > 0);

  return (
    <div className="confirm usage" role="group" aria-label={label}>
      <div className="row tools">
        {children}
        <div className="views" role="group" aria-label="Period">
          {([[24, "24 hours"], [168, "7 days"]] as const).map(([value, words]) => (
            <button key={value} type="button" aria-pressed={hours === value} onClick={() => setHours(value)}>
              {words}
            </button>
          ))}
        </div>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!history && !problem && <p role="status">Loading graphs…</p>}
      {history && groups.length === 0 && (
        <p className="muted">
          Nothing was recorded in {hours === 24 ? "the last 24 hours" : "the last 7 days"}. IBRAMENU records usage every 5 minutes while it's running, so
          the first points appear a few minutes after it starts. {whyEmpty}
        </p>
      )}
      {history &&
        groups.map(({ series, charts }) => (
          <div key={`${series.kind} ${series.ref}`} className="charts" role="group" aria-label={heading(series)}>
            {groups.length > 1 && <h4>{heading(series)}</h4>}
            <div>
              {charts.map(({ metric, dots }) => (
                <UsageChart key={metric.title} name={series.name} metric={metric} dots={dots} history={history} />
              ))}
            </div>
          </div>
        ))}
      {history && groups.length > 0 && (note || hours === 168) && (
        <p className="muted">
          {hours === 168 && "Over 7 days, each point is a half-hour average. "}
          {note}
        </p>
      )}
    </div>
  );
}

/** Names one of several things with graphs. A storage is named with its node. */
function heading(series: UsageSeries): string {
  if (series.kind !== "storage") return series.name;
  const node = series.ref.slice(series.name.length + 1);
  return node ? `${series.name} on ${node}` : `${series.name} (all nodes)`;
}

/** The graphs of one Linux server. */
export function HostUsage({ id, name, onClose }: { id: number; name: string; onClose: () => void }) {
  const [read] = useState(() => (hours: UsageHours, signal: AbortSignal) => getHostUsage(id, hours, signal));
  return (
    <UsageGraphs
      load={read}
      metrics={[load, memory, disk]}
      label={`Usage of ${name}`}
      whyEmpty="A server is only recorded while its agent is connected."
      note="Load per CPU is the 1-minute load average divided by the number of CPUs, so 1.00 means every CPU is busy."
      onClose={onClose}
    />
  );
}

const remembered = "ibramenu.usage.open";

/** Whether the person left the graphs of the Proxmox page open the last time. */
function wasOpen(): boolean {
  try {
    return window.localStorage.getItem(remembered) === "1";
  } catch {
    return false; // the browser doesn't allow it
  }
}

/** The graphs of one Proxmox server: its nodes, its storage, or one guest. */
export function ProxmoxUsage({ id, guests }: { id: number; guests: Guest[] }) {
  const [open, setOpen] = useState(wasOpen);
  const [choice, setChoice] = useState("nodes");
  const [read, setRead] = useState(() => reader(id, "nodes"));
  const select = useId();

  function show(now: boolean) {
    setOpen(now);
    try {
      window.localStorage.setItem(remembered, now ? "1" : "0");
    } catch {
      // It is only a convenience.
    }
  }

  function choose(value: string) {
    setChoice(value);
    const subject: UsageSubject = value === "nodes" || value === "storage" ? value : { guest: Number(value) };
    setRead(() => reader(id, subject));
  }

  const listed = guests.filter((guest) => !guest.template);
  const guest = listed.find((guest) => String(guest.id) === choice);
  return (
    <>
      <h3>Usage history</h3>
      {!open ? (
        <p>
          <button type="button" aria-expanded={false} onClick={() => show(true)}>
            Show graphs
          </button>
        </p>
      ) : (
        <UsageGraphs
          load={read}
          metrics={choice === "storage" ? [storageUse] : [cpu, memory]}
          label="Usage history"
          whyEmpty={
            choice === "nodes"
              ? "A node is only recorded while it's online."
              : choice === "storage"
                ? "Storage is only recorded while it's available."
                : "A guest is only recorded while it's running."
          }
          onClose={() => show(false)}
        >
          <div className="grow">
            <label htmlFor={select} className="hidden">
              Show the usage of
            </label>
            <select id={select} value={choice} onChange={(event) => choose(event.target.value)}>
              <option value="nodes">Nodes</option>
              <option value="storage">Storage</option>
              <optgroup label="Guests">
                {listed.map((guest) => (
                  <option key={guest.id} value={guest.id}>
                    {guest.name ? `${guest.name} (${guest.id})` : guest.id}
                  </option>
                ))}
              </optgroup>
            </select>
          </div>
        </UsageGraphs>
      )}
      {open && guest && guest.status !== "running" && <p className="muted">{guest.name || guest.id} isn't running, so nothing is being recorded for it now.</p>}
    </>
  );
}

const reader = (id: number, subject: UsageSubject) => (hours: UsageHours, signal: AbortSignal) =>
  getProxmoxUsage(id, subject, hours, signal);
