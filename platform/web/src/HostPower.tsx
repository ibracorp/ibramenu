import { useEffect, useRef, useState } from "react";
import { noteAddress, numberAt, parts } from "./address";
import { Menu } from "./Menu";
import { actOnGuest, getJobs, powerHost, type Host, type HostJob, type Job } from "./api";

/** What can be done to a Linux server as a whole. */
export type PowerAction = "reboot" | "shutdown" | "start";

const jobsEvery = 2_000; // milliseconds, while an action runs
const doneFor = 120; // seconds that a finished action stays on the tile

const words: Record<PowerAction, { button: string; yes: string; running: string; done: string; failed: string; warning: string; self: string }> = {
  reboot: {
    button: "Reboot",
    yes: "Yes, reboot",
    running: "Rebooting…",
    done: "Rebooted. Its agent reconnects within a minute.",
    failed: "Couldn't reboot it",
    warning: "Everything running on it is interrupted until it's back.",
    self: "IBRAMENU runs on this server, so it goes offline too until the server is back.",
  },
  shutdown: {
    button: "Shut down",
    yes: "Yes, shut down",
    running: "Shutting down…",
    done: "Shut down.",
    failed: "Couldn't shut it down",
    warning: "Everything running on it stops until you start it again.",
    self: "IBRAMENU runs on this server. Once it's shut down, you can only start it again from Proxmox.",
  },
  start: {
    button: "Start",
    yes: "Start",
    running: "Starting…",
    done: "Started. Its agent connects within a minute.",
    failed: "Couldn't start it",
    warning: "",
    self: "",
  },
};

/** For a server that IBRAMENU runs on and that isn't a Proxmox guest. */
const selfShutdown = "IBRAMENU runs on this server. Once it's shut down, you can't start it again from here.";

/**
 * How IBRAMENU reaches this server's power. A server that is a Proxmox guest
 * is started, shut down and rebooted through Proxmox, with the action token
 * of its Proxmox server, so it works even while the agent is offline. Any
 * other server is asked through its agent, which must be connected and
 * allowed to manage the system.
 */
export function powerWay(host: Host): "proxmox" | "agent" | undefined {
  if (host.guest?.canAct) return "proxmox";
  return host.connected && host.limits?.system === "manage" ? "agent" : undefined;
}

/** What IBRAMENU can do to this server right now. */
export function powerActions(host: Host): PowerAction[] {
  switch (powerWay(host)) {
    case "proxmox":
      if (host.guest?.status === "running") return ["reboot", "shutdown"];
      return host.guest?.status === "stopped" ? ["start"] : [];
    case "agent":
      return ["reboot", "shutdown"];
    default:
      return [];
  }
}

/** The changes that the tile follows for the server's agent. */
interface AgentJobs {
  jobs?: HostJob[];
  busy: boolean;
  started: (job: HostJob) => void;
}

/** Reboot, shut down and start for one server's tile: what is offered, the question and how it went. */
export function usePower(host: Host, allowed: boolean, agent: AgentJobs, onChanged: () => void) {
  const guest = host.guest;
  const way = powerWay(host);
  const actions = allowed ? powerActions(host) : [];
  // The address can ask for the question, such as /linux/3/reboot or /linux/3/shutdown.
  // Home's "needs a reboot" and the quick search lead here.
  const [asking, setAsking] = useState<PowerAction | undefined>(() => {
    const path = window.location.pathname;
    const asked = parts(path)[2];
    return numberAt(path, 1) === host.id && (asked === "reboot" || asked === "shutdown") && actions.includes(asked) ? asked : undefined;
  });
  const [job, setJob] = useState<{ action: PowerAction; job: Job }>();
  const [problem, setProblem] = useState("");
  const following = job?.job.state === "running";
  const running = following || (way === "agent" && agent.busy);
  const jobId = job?.job.id;
  const connection = guest?.connectionId;

  useEffect(() => {
    if (!following || connection === undefined) return;
    const controller = new AbortController();
    const timer = setInterval(async () => {
      try {
        const next = (await getJobs(connection, controller.signal)).find((one) => one.id === jobId);
        if (!next || controller.signal.aborted) return;
        setJob((before) => before && { ...before, job: next });
        if (next.state !== "running") onChanged();
      } catch {
        // The next look tries again.
      }
    }, jobsEvery);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  }, [following, connection, jobId, onChanged]);

  // The question opens at the foot of the tile, which can be a screen below the button on a phone.
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (asking) void box.current?.scrollIntoView?.({ block: "center", behavior: "smooth" });
  }, [asking]);

  /** Closes the question. The address no longer asks it, so a reload doesn't bring it back. */
  function close() {
    setAsking(undefined);
    noteAddress(`/linux/${host.id}`);
  }

  async function act(action: PowerAction) {
    close();
    setProblem("");
    try {
      if (way === "agent" && action !== "start") {
        // The tile's list of latest changes shows how it goes.
        agent.started(await powerHost(host.id, action));
      } else if (guest) {
        setJob({ action, job: await actOnGuest(guest.connectionId, guest.id, action) });
      }
    } catch (error) {
      setProblem(`${words[action].failed}: ${(error as Error).message}`);
    }
  }

  // One server that is off has a single Start button. One that runs has a short Power menu.
  const buttons =
    actions.length === 0 ? null : actions.includes("start") ? (
      <button type="button" className="quiet" aria-label={`Start ${host.name}`} aria-disabled={running} onClick={() => !running && void act("start")}>
        Start
      </button>
    ) : (
      <Menu
        quiet
        label="Power"
        name={`Power for ${host.name}`}
        listLabel={`Power for ${host.name}`}
        disabled={running}
        choices={actions.map((action) => [words[action].button, () => setAsking(action)])}
      />
    );

  const question = asking && actions.includes(asking) && (
    <div className="confirm ask" role="group" aria-label="Confirm the action" ref={box}>
      <p>
        <strong>
          {words[asking].button} {host.name}?
        </strong>{" "}
        {words[asking].warning}
      </p>
      {way === "agent" && asking === "shutdown" && !host.self && <p>You can't start it again from IBRAMENU.</p>}
      {host.self && <p className="bad">{way === "agent" && asking === "shutdown" ? selfShutdown : words[asking].self}</p>}
      <div className="row">
        <button type="button" aria-label={`${words[asking].yes} ${host.name}`} onClick={() => void act(asking)}>
          {words[asking].yes}
        </button>
        <button type="button" onClick={close}>
          Cancel
        </button>
      </div>
    </div>
  );

  let status = null;
  if (problem) {
    status = (
      <p role="alert" className="bad">
        {problem}
      </p>
    );
  } else if (job?.job.state === "running") {
    status = <p role="status" className="working">{words[job.action].running}</p>;
  } else if (job?.job.state === "ok") {
    // A finished action leaves the tile after a while: the tile itself shows how the server is.
    if (Date.now() / 1000 - (job.job.finishedAt ?? 0) < doneFor) status = <p className="muted">{words[job.action].done}</p>;
  } else if (job) {
    status = (
      <p role="alert" className="bad wrap">
        {job.job.state === "failed" ? `${words[job.action].failed}: ${job.job.detail}` : `IBRAMENU couldn't find out how this ended. ${job.job.detail ?? ""}`}
      </p>
    );
  }

  // While a reboot runs and just after it, the server's last report is from before it.
  const recent = (finishedAt?: number) => Date.now() / 1000 - (finishedAt ?? 0) < doneFor;
  const asked = agent.jobs?.[0];
  const rebooting =
    (job?.action === "reboot" && (job.job.state === "running" || (job.job.state === "ok" && recent(job.job.finishedAt)))) ||
    (asked?.action === "reboot" && (asked.state === "queued" || asked.state === "running" || (asked.state === "ok" && recent(asked.finishedAt))));

  return { actions, buttons, question, status, rebooting, busy: running, ask: (action: PowerAction) => !running && setAsking(action) };
}
