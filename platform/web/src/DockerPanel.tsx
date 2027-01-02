import { AllowCommand } from "./Allow";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useCan } from "./Role";
import {
  actOnContainer,
  actOnProject,
  getContainer,
  getContainerLog,
  getDocker,
  type Container,
  type ContainerAction,
  type ContainerDetail,
  type ContainerLog,
  type ContainerPort,
  type DockerView,
  type HostJob,
} from "./api";
import { DockerResources } from "./DockerResources";
import { HostJobList, useHostJobs } from "./HostJobs";
import { formatTime } from "./format";
import { matches, NoMatch, SortHeading, TableTools, useSort, useTableTools } from "./TableTools";
import { Question } from "./Question";

const logLines = 200;

/** Says what state a container is in, in words, and whether that is a worry. */
export function containerState(container: Container): { words: string; tone?: "good" | "bad" } {
  switch (container.state) {
    case "running":
      if (container.health === "unhealthy") return { words: "Running, but failing its health check", tone: "bad" };
      if (container.health === "starting") return { words: "Running, health check still starting" };
      return { words: container.health === "healthy" ? "Running, healthy" : "Running", tone: "good" };
    case "exited": {
      // Docker's words are "Exited (1) 2 minutes ago". Code 0 is a normal end.
      const code = /^Exited \((\d+)\)/.exec(container.status)?.[1];
      return code && code !== "0" ? { words: `Stopped with an error (code ${code})`, tone: "bad" } : { words: "Stopped" };
    }
    case "restarting":
      return { words: "Keeps restarting", tone: "bad" };
    case "dead":
      return { words: "Dead", tone: "bad" };
    case "paused":
      return { words: "Paused" };
    case "created":
      return { words: "Created, never started" };
    default:
      return { words: container.status || container.state };
  }
}

/** Writes a port the way Docker does, such as "0.0.0.0:8080 to 80/tcp". */
export function formatPort(port: ContainerPort): string {
  const inside = `${port.private}/${port.type}`;
  if (!port.public) return `${inside} (not published)`;
  return `${port.hostIp ? `${port.hostIp.includes(":") ? `[${port.hostIp}]` : port.hostIp}:` : ""}${port.public} to ${inside}`;
}

const actionWords: Record<ContainerAction, string> = { start: "Start", stop: "Stop", restart: "Restart" };

/** What a person is asked to confirm before it is done. */
type Asking = { action: ContainerAction; container?: Container; project?: string };

/** Docker on one Linux server: its Compose projects and containers. */
export function DockerPanel({ id, name, canManage: allowed, offer }: { id: number; name: string; canManage: boolean; offer?: ReactNode }) {
  // What the server allows, and what the person may do.
  const can = useCan();
  const canManage = allowed && can.operate;
  const [view, setView] = useState<DockerView>();
  const [problem, setProblem] = useState("");
  const [asking, setAsking] = useState<Asking>();
  const [actionProblem, setActionProblem] = useState("");
  const [detail, setDetail] = useState<ContainerDetail>();
  const [log, setLog] = useState<{ name: string; log: ContainerLog }>();
  const [readProblem, setReadProblem] = useState("");
  const [reading, setReading] = useState("");
  // The search and the filter above the containers.
  const tools = useTableTools<"all" | "running" | "stopped" | "worry">("all", `docker ${id}`);
  // Each Compose project keeps its own table, so the containers are sorted inside their project.
  const sort = useSort<Container>(`docker ${id}`, {
    Container: (container) => container.name,
    State: (container) => containerState(container).words,
    Image: (container) => container.image,
  });

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const answer = await getDocker(id, signal);
        if (signal?.aborted) return;
        setView(answer);
        setProblem("");
      } catch (error) {
        if (!signal?.aborted) setProblem((error as Error).message);
      }
    },
    [id],
  );
  const { jobs, problem: jobsProblem, busy, refresh, started } = useHostJobs(id, () => void load());

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal).then(() => {
      if (!controller.signal.aborted) void refresh();
    });
    return () => controller.abort();
  }, [load, refresh]);

  async function act(what: Asking) {
    setActionProblem("");
    try {
      const job: HostJob = what.container
        ? await actOnContainer(id, what.container.id, what.action)
        : await actOnProject(id, what.project ?? "", what.action);
      started(job);
      setAsking(undefined);
    } catch (error) {
      setActionProblem((error as Error).message);
      // The list may be out of date: an update makes a container again, under a new ID.
      setAsking(undefined);
      void load();
    }
  }

  async function read(container: Container, what: "detail" | "log") {
    setReading(container.id);
    setReadProblem("");
    try {
      if (what === "detail") {
        setLog(undefined);
        setDetail(await getContainer(id, container.id));
      } else {
        setDetail(undefined);
        setLog({ name: container.name, log: await getContainerLog(id, container.id, logLines) });
      }
    } catch (error) {
      setDetail(undefined);
      setLog(undefined);
      setReadProblem((error as Error).message);
    } finally {
      setReading("");
    }
  }

  const facts = view?.facts;
  const containers = view?.containers ?? [];
  const isRunning = (container: Container) => container.state === "running" || container.state === "restarting";
  const worries = containers.filter((container) => containerState(container).tone === "bad");
  const shownContainers = sort.sorted(
    containers.filter(
      (container) =>
        (tools.view === "all" ||
          (tools.view === "running" && isRunning(container)) ||
          (tools.view === "stopped" && !isRunning(container)) ||
          (tools.view === "worry" && worries.includes(container))) &&
        matches(
          tools.words,
          container.name,
          container.image,
          container.project,
          containerState(container).words,
          container.ports?.filter((port) => port.public).map(formatPort).join(" "),
        ),
    ),
  );
  const projects = [...new Set(shownContainers.flatMap((container) => (container.project ? [container.project] : [])))];
  const alone = shownContainers.filter((container) => !container.project);

  const table = (list: Container[], label: string) => (
    <div className="scroll">
      <table aria-label={label}>
        <thead>
          <tr>
            <SortHeading sort={sort} name="Container" />
            <SortHeading sort={sort} name="State" />
            <SortHeading sort={sort} name="Image" />
            <th scope="col">Ports</th>
            <th scope="col">
              <span className="hidden">Details, log{canManage ? " and actions" : ""}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((container) => {
            const state = containerState(container);
            const running = container.state === "running" || container.state === "restarting";
            const button = (action: ContainerAction) => (
              <button
                type="button"
                aria-label={`${actionWords[action]} ${container.name}`}
                aria-disabled={busy}
                onClick={() => !busy && setAsking({ action, container })}
              >
                {actionWords[action]}
              </button>
            );
            return (
              <tr key={container.id}>
                <th scope="row">{container.name}</th>
                <td className={state.tone} title={container.status}>
                  {state.words}
                </td>
                <td>{container.image}</td>
                <td className="wrap">{container.ports?.filter((port) => port.public).map(formatPort).join(", ")}</td>
                <td>
                  <button
                    type="button"
                    aria-label={`Details of ${container.name}`}
                    aria-disabled={reading === container.id}
                    onClick={() => void read(container, "detail")}
                  >
                    Details
                  </button>
                  <button
                    type="button"
                    aria-label={`Log of ${container.name}`}
                    aria-disabled={reading === container.id}
                    onClick={() => void read(container, "log")}
                  >
                    Log
                  </button>
                  {canManage && !running && button("start")}
                  {canManage && running && button("restart")}
                  {canManage && running && button("stop")}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );

  return (
    <div className="confirm">
      <h3>Docker on {name}</h3>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!view && !problem && <p role="status" className="working">Loading…</p>}
      {facts && !facts.installed && (
        <p className="muted">
          Docker isn't installed on this server, or it isn't using the default socket <code>/var/run/docker.sock</code>.
        </p>
      )}
      {facts && !facts.installed && offer}
      {facts?.installed && !facts.running && (
        <p className="bad">Docker isn't responding. Check the "docker" service under Services.</p>
      )}
      {facts?.running && (
        <>
          <p className="muted">
            Docker {facts.version}
            {facts.compose ? `, Compose ${facts.compose}` : ", no Compose plugin"}
            {facts.storageDriver ? `, storage driver ${facts.storageDriver}` : ""}. {facts.containersRunning} of{" "}
            {facts.containers} {facts.containers === 1 ? "container is" : "containers are"} running.
          </p>
          {worries.length > 0 && (
            <p className="bad">
              {worries.length === 1 ? "One container needs" : `${worries.length} containers need`} attention:{" "}
              {worries.map((container) => container.name).join(", ")}.
            </p>
          )}
          {view?.cut && <p className="bad">This server has more containers than can be listed here.</p>}
          {containers.length === 0 && <p className="muted">This server has no containers.</p>}
          {containers.length > 0 && (
            <TableTools
              label="Search by name, image or project"
              words={tools.words}
              onWords={tools.setWords}
              views={[
                { name: "all", label: "All", count: containers.length },
                { name: "running", label: "Running", count: containers.filter(isRunning).length },
                { name: "stopped", label: "Stopped", count: containers.filter((container) => !isRunning(container)).length },
                ...(worries.length > 0 ? [{ name: "worry" as const, label: "Needs attention", count: worries.length }] : []),
              ]}
              view={tools.view}
              onView={tools.setView}
              shown={shownContainers.length}
              total={containers.length}
              sort={sort}
            />
          )}
          {containers.length > 0 && shownContainers.length === 0 && (
            <NoMatch
              what="containers"
              onClear={() => {
                tools.setWords("");
                tools.setView("all");
              }}
            />
          )}
          <div className="projects">
          {projects.map((project) => {
            // The buttons act on the whole project, so they look at all of its containers, shown or not.
            const all = containers.filter((container) => container.project === project);
            const members = shownContainers.filter((container) => container.project === project);
            const anyRunning = all.some(isRunning);
            const where = all.find((container) => container.projectFiles)?.projectFiles;
            const button = (action: ContainerAction) => (
              <button
                type="button"
                aria-label={`${actionWords[action]} project ${project}`}
                aria-disabled={busy}
                onClick={() => !busy && setAsking({ action, project })}
              >
                {actionWords[action]} all
              </button>
            );
            return (
              <div key={project} role="group" aria-label={`Compose project ${project}`}>
                <div className="row">
                  <h4>Compose project {project}</h4>
                  {where && (
                    <p className="muted">
                      Compose file: <code className="wrap">{where}</code>
                    </p>
                  )}
                  {canManage && !anyRunning && button("start")}
                  {canManage && anyRunning && button("restart")}
                  {canManage && anyRunning && button("stop")}
                </div>
                {table(members, `Containers of ${project}`)}
              </div>
            );
          })}
          </div>
          {alone.length > 0 && (
            <div role="group" aria-label="Containers without a Compose project">
              {projects.length > 0 && <h4>Containers without a Compose project</h4>}
              {table(alone, "Containers without a Compose project")}
            </div>
          )}
          {!allowed && can.operate && (
            <p className="muted">
              Docker is read-only on this server. To start, stop and update containers from here, run <AllowCommand change="docker=manage" /> on the server, as root.
            </p>
          )}
        </>
      )}
      {asking && (
        <Question
          key={`${asking.action} ${asking.project ?? asking.container?.name ?? ""}`}
          label="Confirm the action"
          title={confirmWords(asking, name)}
          yes={`Yes, ${asking.action}`}
          onYes={() => void act(asking)}
          onCancel={() => setAsking(undefined)}
        />
      )}
      {actionProblem && (
        <p role="alert" className="bad">
          {actionProblem}
        </p>
      )}
      <HostJobList jobs={jobs} problem={jobsProblem} />
      {readProblem && (
        <p role="alert" className="bad">
          {readProblem}
        </p>
      )}
      {detail && <Details detail={detail} onClose={() => setDetail(undefined)} />}
      {log && (
        <>
          <h4>Log of {log.name}</h4>
          <p className="muted">
            {log.log.text
              ? `Up to the last ${logLines} lines, oldest first, with timestamps${
                  log.log.cut ? ". Earlier lines were cut because the log is long" : ""
                }.`
              : "This container hasn't logged anything."}
          </p>
          {log.log.text && (
            <pre className="log" tabIndex={0} aria-label={`Log of ${log.name}`}>
              {log.log.text}
            </pre>
          )}
          <div className="row">
            <button type="button" onClick={() => setLog(undefined)}>
              Close log
            </button>
          </div>
        </>
      )}
      {facts?.running && (
        <DockerResources
          id={id}
          name={name}
          canUpdate={canManage && Boolean(facts.compose)}
          canRemove={canManage}
          whyNot={canManage ? "This server has no Compose plugin, so images can't be updated from here." : ""}
          busy={busy}
          onStarted={started}
        />
      )}
      {view && (
        <div className="row">
          <button type="button" onClick={() => void load()}>
            Refresh
          </button>
        </div>
      )}
    </div>
  );
}

function confirmWords(asking: Asking, host: string): string {
  const what = asking.container ? asking.container.name : `every container in the Compose project ${asking.project}`;
  switch (asking.action) {
    case "start":
      return `Start ${what} on ${host}?`;
    case "stop":
      return `Stop ${what} on ${host}? Whatever it serves will be unavailable until you start it again. Nothing is deleted.`;
    default:
      return `Restart ${what} on ${host}? It stops and starts again, so whatever it serves will be briefly unavailable.`;
  }
}

/** Docker writes times such as "2026-01-02T03:04:05.123456789Z". */
function formatDockerTime(text?: string): string {
  const time = text ? Date.parse(text) : NaN;
  return Number.isNaN(time) ? "" : formatTime(time / 1000);
}

function Details({ detail, onClose }: { detail: ContainerDetail; onClose: () => void }) {
  const state = containerState(detail);
  const facts: [string, string][] = [
    ["Image", detail.image],
    ["Made", detail.created ? formatTime(detail.created) : ""],
    ["Last started", formatDockerTime(detail.startedAt)],
    ["Last stopped", detail.state === "running" ? "" : formatDockerTime(detail.finishedAt)],
    ["Exit code", detail.state === "running" ? "" : String(detail.exitCode)],
    ["Restarted by Docker", detail.restarts > 0 ? `${detail.restarts} times` : ""],
    ["Restart policy", detail.restartPolicy && detail.restartPolicy !== "no" ? detail.restartPolicy : "never"],
    ["Network mode", detail.networkMode ?? ""],
    ["Networks", (detail.attachments ?? []).map((a) => (a.ip ? `${a.network} (${a.ip})` : a.network)).join(", ")],
    ["Ports", (detail.ports ?? []).map(formatPort).join(", ")],
    ["Compose project", detail.project ? `${detail.project}, service ${detail.service ?? ""}` : ""],
  ];
  return (
    <>
      <h4>Details of {detail.name}</h4>
      <p className={state.tone}>{detail.state === "exited" ? `Stopped (exit code ${detail.exitCode})` : state.words}</p>
      {detail.error && <p className="bad wrap">Docker's error: {detail.error}</p>}
      {detail.oomKilled && <p className="bad">It was killed for using more memory than its limit (out of memory).</p>}
      {detail.health === "unhealthy" && (
        <p className="bad wrap">
          Its health check has failed {detail.failingChecks ?? 0} times in a row
          {detail.healthOutput ? `. Last output: ${detail.healthOutput}` : "."}
        </p>
      )}
      {detail.privileged && <p className="bad">It runs privileged: it can do anything root can do on the server.</p>}
      {detail.dockerSocket && (
        <p className="bad">It can reach the server's Docker socket, so it can control every container on the server.</p>
      )}
      <div className="scroll">
        <table aria-label={`Details of ${detail.name}`}>
          <tbody>
            {facts
              .filter(([, value]) => value)
              .map(([label, value]) => (
                <tr key={label}>
                  <th scope="row">{label}</th>
                  <td className="wrap">{value}</td>
                </tr>
              ))}
          </tbody>
        </table>
      </div>
      {detail.mounts && detail.mounts.length > 0 && (
        <div className="scroll">
          <table aria-label={`Storage of ${detail.name}`}>
            <thead>
              <tr>
                <th scope="col">On the server</th>
                <th scope="col">In the container</th>
                <th scope="col">Type</th>
              </tr>
            </thead>
            <tbody>
              {detail.mounts.map((mount) => (
                <tr key={mount.destination}>
                  <td className="wrap">{mount.source}</td>
                  <td className="wrap">{mount.destination}</td>
                  <td>
                    {mount.type === "bind" ? "folder" : mount.type}
                    {mount.readOnly ? ", read-only" : ""}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="muted">The container's environment and command aren't shown, because they often contain passwords.</p>
      <div className="row">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </>
  );
}
