import { AllowCommand } from "./Allow";
import { useRef, useState } from "react";
import { useCan } from "./Role";
import { stopAgentUpdates, updateAllAgents, type AgentRun, type AgentStep, type Host } from "./api";
import { copyText, selectText } from "./copyText";
import { formatTime } from "./format";

const runWords: Record<AgentRun["state"], string> = {
  running: "In progress",
  stopping: "Stopping after the current server",
  ok: "Done, every agent is up to date",
  failed: "Stopped at a failed update",
  stopped: "Stopped manually",
};

const stepWords: Record<AgentStep["state"], string> = {
  waiting: "Waiting for its turn",
  updating: "Updating",
  ok: "Done",
  failed: "Failed",
  skipped: "Not started",
};

export const agentsUnderWay = (run?: AgentRun) => run?.state === "running" || run?.state === "stopping";

/**
 * Replaces the agent program with the one this IBRAMENU hands out, and keeps the server's entry
 * and its access settings. The address and the key to check come from what the agent saved when
 * the server was added.
 */
export const replaceCommand = `dir=/usr/local/lib/ibramenu-agent
server=$(sed -n 's/.*"url":"\\([^"]*\\)".*/\\1/p' /var/lib/ibramenu-agent/server.json)
pin=$(sed -n 's/.*"pin":"\\([^"]*\\)".*/\\1/p' /var/lib/ibramenu-agent/server.json)
curl -fsSk --proto '=https' --pinnedpubkey "$pin" -o "$dir/ibramenu-agent.download" \\
  "$server/agent/v1/agent/$(dpkg --print-architecture)" \\
  && chmod 755 "$dir/ibramenu-agent.download" && "$dir/ibramenu-agent.download" version \\
  && mv -f "$dir/ibramenu-agent.download" "$dir/ibramenu-agent" \\
  && systemctl restart ibramenu-agent`;

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** Why a server's agent isn't updated from here, and what to do. */
function why(reason: "offline" | "policy" | "by-hand") {
  if (reason === "offline") return "Offline. Update it when it's back.";
  if (reason === "policy") {
    return (
      <>
        Set <code>"system"</code> to <code>"manage"</code> in <code>/etc/ibramenu-agent/policy.json</code> on it, as root, or replace the agent by hand. From this
        version on, <AllowCommand change="system=manage" /> does the same.
      </>
    );
  }
  return "Its agent is from a code build, so it can't update itself. Replace it once by hand.";
}

/**
 * Says how many agents are out of date and updates them all with one button: one server at a
 * time, stopping at the first that fails. Servers that can't be updated from here are listed
 * with what to do.
 */
export function AgentUpdates({ hosts, run, onChanged }: { hosts: Host[]; run?: AgentRun; onChanged: () => Promise<void> }) {
  const can = useCan();
  const [asking, setAsking] = useState(false);
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState("");
  const [closed, setClosed] = useState(0);
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const commandText = useRef<HTMLPreElement>(null);

  const outdated = hosts.filter((host) => host.agentUpdate);
  const ready = outdated.filter((host) => host.connected && host.agentUpdate?.way === "button");
  const busy = agentsUnderWay(run);
  const shown = run && (busy || run.startedAt !== closed) ? run : undefined;
  if (outdated.length === 0 && !shown) return null;

  // While a run is under way, the servers it leaves alone are the ones it listed at its start.
  const others = busy
    ? run!.skipped.map((skip) => ({ id: skip.hostId, name: skip.hostName, reason: skip.reason }))
    : outdated
        .filter((host) => !ready.includes(host))
        .map((host) => ({
          id: host.id,
          name: host.name,
          reason: host.agentUpdate!.way === "button" ? ("offline" as const) : (host.agentUpdate!.way as "policy" | "by-hand"),
        }));
  const byHand = others.some((other) => other.reason !== "offline");
  const version = outdated[0]?.agentUpdate?.version;

  async function start() {
    setSending(true);
    setProblem("");
    try {
      await updateAllAgents();
      setAsking(false);
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setSending(false);
    }
  }

  async function stop() {
    setProblem("");
    try {
      await stopAgentUpdates();
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  async function copy() {
    if (await copyText(replaceCommand)) {
      setCopied("yes");
      return;
    }
    selectText(commandText.current);
    setCopied("no");
  }

  return (
    <section className="agent-updates" aria-labelledby="agent-updates-heading">
      <div className="row">
        <h2 id="agent-updates-heading">
          {outdated.length > 0 ? `${plural(outdated.length, "agent is", "agents are")} out of date` : "Agent updates"}
        </h2>
        {version && <span className="muted">Agent {version} is available.</span>}
        {!busy && !asking && ready.length > 0 && can.admin && (
          <button type="button" className="main" onClick={() => setAsking(true)}>
            Update all agents
          </button>
        )}
      </div>
      {!can.admin && ready.length > 0 && !busy && <p className="muted">An administrator can update them.</p>}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {asking && !busy && (
        <div className="confirm ask">
          <p>
            <strong>
              Update the agent on {plural(ready.length, "server", "servers")}: {ready.map((host) => host.name).join(", ")}?
            </strong>{" "}
            One server at a time, stopping at the first that fails. Apps, containers and services keep running. A new agent
            that can't connect within 3 minutes is rolled back.
          </p>
          <div className="row">
            <button type="button" className="main" disabled={sending} onClick={() => void start()}>
              {sending ? "Starting…" : `Update ${plural(ready.length, "agent", "agents")}`}
            </button>
            <button type="button" disabled={sending} onClick={() => setAsking(false)}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {shown && (
        <div className="confirm">
          <h3>
            Agent update of {formatTime(shown.startedAt)}, started by {shown.user}
          </h3>
          <p role={busy ? "status" : undefined} className={shown.state === "ok" ? "good" : busy ? "working" : "bad"}>
            {runWords[shown.state] ?? shown.state}
          </p>
          {shown.detail && <p className="wrap">{shown.detail}</p>}
          <ol className="jobs">
            {shown.steps.map((step) => (
              <li key={step.hostId}>
                <p>
                  <strong>{step.hostName}</strong>
                  {": "}
                  <span className={step.state === "ok" ? "good" : step.state === "failed" ? "bad" : undefined}>
                    {stepWords[step.state] ?? step.state}
                  </span>
                  <span className="muted">
                    {" "}
                    · {step.from} to {step.to}
                  </span>
                </p>
                {step.detail && <p className="wrap">{step.detail}</p>}
              </li>
            ))}
          </ol>
          <div className="row">
            {shown.state === "running" && can.admin && (
              <button type="button" onClick={() => void stop()}>
                Stop after this server
              </button>
            )}
            {!busy && (
              <button type="button" onClick={() => setClosed(shown.startedAt)}>
                Close
              </button>
            )}
          </div>
        </div>
      )}
      {others.length > 0 && (
        <details className="more" open={ready.length === 0 && !busy}>
          <summary>
            {busy || ready.length > 0
              ? `${plural(others.length, "server is", "servers are")} skipped`
              : `${plural(others.length, "server", "servers")} can't be updated from here`}
          </summary>
          <ul className="plain">
            {others.map((other) => (
              <li key={other.id}>
                <strong>{other.name}:</strong> {why(other.reason)}
              </li>
            ))}
          </ul>
        </details>
      )}
      {byHand && (
        <details className="more">
          <summary>Replace an agent by hand</summary>
          <p className="muted">
            Run this on the server as root. It downloads the agent from this IBRAMENU and restarts it. The server stays in
            the list with its settings, and apps and containers aren't touched. After that, updates come through the button.
          </p>
          <pre className="script" data-testid="replace-command" ref={commandText}>
            {replaceCommand}
          </pre>
          <div className="row">
            <button type="button" onClick={() => void copy()}>
              {copied === "yes" ? "Copied" : "Copy command"}
            </button>
            {copied === "no" && (
              <span role="alert" className="bad">
                Copy blocked by the browser. Press Ctrl+C (Cmd+C on a Mac).
              </span>
            )}
          </div>
        </details>
      )}
    </section>
  );
}
