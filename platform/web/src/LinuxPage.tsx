import { noteAddress, numberAt, parts, useArrival } from "./address";
import { PageHead } from "./PageHead";
import { PageLink } from "./PageLink";
import { useCan } from "./Role";
import { useCallback, useContext, useEffect, useRef, useState } from "react";
import { listHosts, newHostCode, removeHost, updateAgent, type AgentPort, type Host, type Level, type LinuxServers } from "./api";
import { DemoContext, NotInDemo } from "./Demo";
import { DockerPanel } from "./DockerPanel";
import { copyText, selectText } from "./copyText";
import { Field, Form } from "./Form";
import { HostJobList, useHostJobs } from "./HostJobs";
import { usePower } from "./HostPower";
import { PatchRunPanel, patchUnderWay } from "./PatchRunPanel";
import { ServicesPanel } from "./ServicesPanel";
import { UpdatesPanel } from "./UpdatesPanel";
import { HostUsage } from "./Usage";
import { formatPart, formatTime, formatUptime, formatUse } from "./format";

const refreshEvery = 10_000; // milliseconds

export function LinuxPage() {
  const demo = useContext(DemoContext);
  const can = useCan();
  const [servers, setServers] = useState<LinuxServers>();
  const [problem, setProblem] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const answer = await listHosts(signal);
      if (signal?.aborted) return;
      setServers(answer);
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

  // A patch run is followed more closely while it is under way.
  const patching = patchUnderWay(servers?.patchRun);
  useEffect(() => {
    if (!patching) return;
    const timer = setInterval(() => void load(), 2_000);
    return () => clearInterval(timer);
  }, [patching, load]);

  return (
    <>
      <PageHead
        title="Linux servers"
        add={can.admin && (demo || servers) ? "Add a server" : undefined}
        startOpen={servers?.hosts.length === 0}
        note={
          servers?.hosts.length === 0 && (
            <p className="empty">No Linux servers added yet.{!can.admin && " An administrator can add one."}</p>
          )
        }
      >
        {demo ? (
          <NotInDemo id="add-host-heading" heading="Add a Linux server">
            The demo's servers are made up, so you can't add your own here. In your own IBRAMENU, this is where you get the one command that adds a server.
          </NotInDemo>
        ) : (
          servers && <AddHost port={servers.agentPort} />
        )}
      </PageHead>
      {problem && (
        <p role="alert" className="bad">
          {servers ? `This may be out of date. ${problem}` : problem}
        </p>
      )}
      {!servers && !problem && <p role="status">Loading…</p>}
      {servers && servers.hosts.length > 0 && (
        <ul className="cards servers">
          {servers.hosts.map((host) => (
            <HostCard key={host.id} host={host} port={servers.agentPort} onRemoved={load} />
          ))}
        </ul>
      )}
      {servers && <PatchRunPanel hosts={servers.hosts} run={servers.patchRun} onChanged={load} />}
    </>
  );
}

const levelWords: Record<Level, string> = { off: "off", "read-only": "read-only", manage: "manage" };

/**
 * Whether version a is newer than version b. A preview such as "3.0.0-preview.2" comes before the
 * version it is named after. Any other suffix, such as "-dev", does not count. The agent decides
 * by the same rule (internal/agent/release).
 */
export function newerVersion(a: string, b: string): boolean {
  const parts = (text: string) => {
    const [core = "", ...rest] = text.split("-");
    const preview = /^preview\.([1-9]\d*)$/.exec(rest.join("-"));
    return [...core.split(".").map(Number), preview ? Number(preview[1]) : Infinity];
  };
  const [x, y] = [parts(a), parts(b)];
  if (x.length !== 4 || y.length !== 4 || [...x.slice(0, 3), ...y.slice(0, 3)].some((part) => !Number.isInteger(part))) return false;
  for (let i = 0; i < 4; i++) {
    if (x[i] !== y[i]) return (x[i] ?? 0) > (y[i] ?? 0);
  }
  return false;
}

function HostCard({ host, port, onRemoved }: { host: Host; port?: AgentPort; onRemoved: () => Promise<void> }) {
  const [asking, setAsking] = useState(false);
  // The address can name this server and what is open for it, such as /linux/3/docker.
  const [opened] = useState(() => {
    const path = window.location.pathname;
    if (numberAt(path, 1) !== host.id) return undefined;
    const panel = parts(path)[2] ?? "";
    // A panel that this server doesn't offer stays closed.
    const offered =
      (panel === "services" && host.limits?.services !== "off") ||
      (panel === "docker" && host.limits?.docker !== "off") ||
      ((panel === "updates" || panel === "usage") && host.limits?.system !== "off");
    return offered && host.limits ? panel : "";
  });
  const { arrived, card } = useArrival<HTMLLIElement>(opened !== undefined);
  const [services, setServices] = useState(opened === "services");
  const [updates, setUpdates] = useState(opened === "updates");
  const [docker, setDocker] = useState(opened === "docker");
  const [usage, setUsage] = useState(opened === "usage");
  /** Opens or closes a panel, and keeps the address in step, so that a reload or a shared link shows the same. */
  const toggle = (panel: string, open: boolean, set: (open: boolean) => void) => {
    set(open);
    setLatest(open ? panel : "");
    noteAddress(open ? `/linux/${host.id}/${panel}` : `/linux/${host.id}`);
  };
  // What was opened last is brought into view: on a phone it is a screen below its button.
  const [latest, setLatest] = useState(opened ?? "");
  const shown = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (latest) void shown.current?.scrollIntoView?.({ block: "start", behavior: "smooth" });
  }, [latest]);
  const open = (panel: string) => ({ className: "opened", ref: latest === panel ? shown : undefined });
  const [problem, setProblem] = useState("");
  const can = useCan();
  const { facts, limits } = host;
  const power = usePower(host, can.operate, onRemoved);
  const agentJobs = useHostJobs(host.id, () => void onRemoved());
  const release = facts ? port?.releases?.[facts.arch] : undefined;
  const newer = host.connected && release && host.agentVersion && newerVersion(release, host.agentVersion) ? release : "";

  async function update() {
    setProblem("");
    try {
      agentJobs.started(await updateAgent(host.id));
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  async function remove() {
    try {
      await removeHost(host.id);
      await onRemoved();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <li ref={card} className={arrived ? "target" : undefined}>
      <div className="row">
        <strong>{host.name}</strong>
        {power.buttons}
        {!asking && can.admin && (
          <button type="button" className="quiet" aria-label={`Remove ${host.name}`} onClick={() => setAsking(true)}>
            Remove
          </button>
        )}
      </div>
      {host.connected ? (
        <p className="good">Connected{host.agentVersion ? `, agent ${host.agentVersion}` : ""}</p>
      ) : (
        <p className="bad">
          {host.lastSeen
            ? `Offline. Its agent last connected on ${formatTime(host.lastSeen)}.`
            : "The agent hasn't connected yet. This can take up to a minute after you run the command."}
        </p>
      )}
      {host.agentNote && <p className="bad">{host.agentNote}</p>}
      {newer && (
        <p>
          Agent version {newer} is available.{" "}
          {!can.admin ? (
            <span className="muted">An administrator can update it.</span>
          ) : limits?.system === "manage" ? (
            <button type="button" aria-label={`Update agent on ${host.name}`} aria-disabled={agentJobs.busy} onClick={() => !agentJobs.busy && void update()}>
              Update agent
            </button>
          ) : (
            <span className="muted">
              System access on this server isn't set to manage, so the agent can't be updated from here. To update it, uninstall the agent on the server and add the server again.
            </span>
          )}
        </p>
      )}
      <HostJobList jobs={agentJobs.jobs} problem={agentJobs.problem} />
      {facts && (
        <>
          <p className="muted">
            {[facts.os, facts.virtualization && kindOfMachine(facts.virtualization), facts.arch].filter(Boolean).join(", ")}
          </p>
          <dl className="facts">
            <Tile name="Memory" value={formatUse(facts.memoryUsed, facts.memoryTotal)} part={facts.memoryTotal > 0 ? facts.memoryUsed / facts.memoryTotal : undefined} />
            <Tile name="Disk" value={formatUse(facts.diskUsed, facts.diskTotal)} part={facts.diskTotal > 0 ? facts.diskUsed / facts.diskTotal : undefined} />
            <Tile name="Load" value={`${facts.load1.toFixed(2)} on ${facts.cpus} ${facts.cpus === 1 ? "CPU" : "CPUs"}`} />
            <Tile name="Uptime" value={formatUptime(facts.uptimeSeconds) || "Just started"} />
          </dl>
          {facts.rebootRequired && !power.rebooting && (
            <p className="bad needs-reboot">
              This server needs a reboot to finish an installed update.
              {power.actions.includes("reboot") ? (
                <button type="button" aria-label={`Reboot now: ${host.name}`} aria-disabled={power.busy} onClick={() => power.ask("reboot")}>
                  Reboot now
                </button>
              ) : (
                can.operate &&
                host.guest &&
                !host.guest.canAct && (
                  <span className="muted">
                    {" "}
                    To reboot it from here, turn on actions for its Proxmox server.
                  </span>
                )
              )}
            </p>
          )}
          {facts.diskTotal > 0 && facts.diskUsed / facts.diskTotal >= 0.9 && (
            <p className="bad">The disk is {formatPart(facts.diskUsed / facts.diskTotal)} full.</p>
          )}
        </>
      )}
      {!facts && limits?.system === "off" && (
        <p className="muted">This server doesn't give IBRAMENU access to its system.</p>
      )}
      {host.problem && <p className="bad">Couldn't read its system: {host.problem}</p>}
      {host.guest && (
        <p className="muted">
          This is {host.guest.kind === "vm" ? "VM" : "container"} {host.guest.id}
          {host.guest.name && host.guest.name !== host.name ? ` (${host.guest.name})` : ""} on Proxmox node {host.guest.node}.{" "}
          <PageLink to={`/proxmox/${host.guest.connectionId}/${host.guest.id}`}>View in Proxmox</PageLink>
        </p>
      )}
      <div className="row open-buttons">
        {host.connected && limits && limits.services !== "off" && (
          <button type="button" aria-label={`Services on ${host.name}`} aria-expanded={services} onClick={() => toggle("services", !services, setServices)}>
            Services
          </button>
        )}
        {host.connected && limits && limits.system !== "off" && (
          <button type="button" aria-label={`Updates for ${host.name}`} aria-expanded={updates} onClick={() => toggle("updates", !updates, setUpdates)}>
            Updates
          </button>
        )}
        {host.connected && limits && limits.docker !== "off" && (
          <button type="button" aria-label={`Docker on ${host.name}`} aria-expanded={docker} onClick={() => toggle("docker", !docker, setDocker)}>
            Docker
          </button>
        )}
        {limits && limits.system !== "off" && (
          <button type="button" aria-label={`Usage of ${host.name}`} aria-expanded={usage} onClick={() => toggle("usage", !usage, setUsage)}>
            Usage
          </button>
        )}
      </div>
      {(facts || limits) && (
        <details className="more">
          <summary>Details</summary>
          {facts && <p className="muted">Kernel {facts.kernel}</p>}
          {limits && (
            <p className="muted">
              Access: system {levelWords[limits.system]}, services {levelWords[limits.services]}, Docker{" "}
              {levelWords[limits.docker]}. Only root on that server can change this, in{" "}
              <code>/etc/ibramenu-agent/policy.json</code>.
            </p>
          )}
        </details>
      )}
      {usage && (
        <div {...open("usage")}>
          <HostUsage id={host.id} name={host.name} onClose={() => toggle("usage", false, setUsage)} />
        </div>
      )}
      {services && host.connected && (
        <div {...open("services")}>
          <ServicesPanel id={host.id} name={host.name} canManage={limits?.services === "manage"} />
        </div>
      )}
      {updates && host.connected && (
        <div {...open("updates")}>
          <UpdatesPanel id={host.id} name={host.name} canManage={limits?.system === "manage"} />
        </div>
      )}
      {docker && host.connected && (
        <div {...open("docker")}>
          <DockerPanel id={host.id} name={host.name} canManage={limits?.docker === "manage"} />
        </div>
      )}
      {power.status}
      {power.question}
      {asking && (
        <div className="opened asking">
          <p>
            Remove this server? IBRAMENU forgets its key, so its agent can no longer connect. Nothing changes on the server itself. To uninstall the agent as well, run this on the server as root:
          </p>
          <pre>/usr/local/lib/ibramenu-agent/ibramenu-agent uninstall</pre>
          <div className="row">
            <button type="button" aria-label={`Yes, remove ${host.name}`} onClick={() => void remove()}>
              Yes, remove
            </button>
            <button type="button" onClick={() => setAsking(false)}>
              Keep
            </button>
          </div>
        </div>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </li>
  );
}

function Tile({ name, value, part }: { name: string; value: string; part?: number }) {
  return (
    <div>
      <dt>{name}</dt>
      <dd>
        {value}
        {part !== undefined && <progress className={part >= 0.9 ? "use full" : "use"} max={1} value={Math.min(1, Math.max(0, part))} aria-label={`${name} in use`} />}
      </dd>
    </div>
  );
}

/** Says what systemd's word for the kind of machine means. */
function kindOfMachine(virtualization: string): string {
  if (virtualization === "lxc") return "container (LXC)";
  if (["kvm", "qemu"].includes(virtualization)) return "virtual machine";
  return virtualization;
}

/** Puts a value in a shell command so that the shell takes it as it is. */
const quote = (value: string) => `'${value.replaceAll("'", "'\\''")}'`;

/** The command that installs the agent on a server and adds the server. */
export function installCommand(address: string, pin: string, code: string): string {
  const server = quote(address);
  return (
    `curl -fsSk --pinnedpubkey ${quote(pin)} ${server}/agent/v1/install.sh | $(command -v sudo) sh -s -- ` +
    `--server ${server} --pin ${quote(pin)} --code ${quote(code)} ` +
    "--system read-only --services read-only --docker read-only"
  );
}

/** Reads what was typed as the address of this IBRAMENU, as agents reach it. */
export function agentAddress(typed: string, port: string): string | undefined {
  let text = typed.trim();
  if (!text) return undefined;
  if (!/^[a-z]+:\/\//i.test(text)) text = `https://${text}`;
  try {
    const url = new URL(text);
    if (url.protocol !== "https:" || url.username || url.pathname !== "/" || url.search || url.hash) return undefined;
    // Only what a name or an IP address is made of, although the command quotes it too.
    if (!/^(\[[0-9a-f:.]+\]|[a-z0-9]([a-z0-9.-]*[a-z0-9])?)$/i.test(url.hostname)) return undefined;
    return `https://${url.hostname}:${url.port || port}`;
  } catch {
    return undefined;
  }
}

function AddHost({ port }: { port?: AgentPort }) {
  const [command, setCommand] = useState<{ text: string; expiresAt: number }>();
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const commandText = useRef<HTMLPreElement>(null);

  if (!port) {
    return (
      <section aria-labelledby="add-host-heading">
        <h2 id="add-host-heading">Add a Linux server</h2>
        <p>
          The agent port is turned off, so servers can't be added. It's on unless <code>IBRAMENU_AGENT_LISTEN</code> is set to <code>off</code>.
        </p>
      </section>
    );
  }

  async function make(values: FormData) {
    const address = agentAddress(String(values.get("agentAddress")), port!.port);
    if (!address) throw new Error("Enter the hostname or IP address of this IBRAMENU server, such as 192.0.2.20.");
    const { code, expiresAt } = await newHostCode();
    setCopied("");
    setCommand({ text: installCommand(address, port!.pin, code), expiresAt });
  }

  async function copy() {
    if (!command) return;
    if (await copyText(command.text)) {
      setCopied("yes");
      return;
    }
    // The browser did not allow it: mark the command, so one key press copies it.
    selectText(commandText.current);
    setCopied("no");
  }

  return (
    <section aria-labelledby="add-host-heading">
      <h2 id="add-host-heading">Add a Linux server</h2>
      <p>
        IBRAMENU manages a Linux server through a small agent that you install on it. The agent connects out to IBRAMENU, so the server doesn't need any open ports. Tested on Debian and Ubuntu.
      </p>
      {port.architectures.length === 0 && (
        <p className="bad">
          This IBRAMENU has no agent binaries to serve, so the command below will fail. The guide explains where to put them, under "Linux servers".
        </p>
      )}
      <Form button={command ? "Generate a new command" : "Show the command"} onSend={make}>
        <Field
          name="agentAddress"
          label="Address of this IBRAMENU, as seen from the Linux server"
          hint={`A hostname or IP address. Agents connect to port ${port.port}, which must be reachable from the server.`}
          defaultValue={window.location.hostname}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
      </Form>
      {command && (
        <>
          <p>
            Run this on the Linux server, as root or as a user with <code>sudo</code>. It only uses <code>sudo</code> if it's installed. It works once, until{" "}
            {formatTime(command.expiresAt)}.
          </p>
          <pre className="wrap" data-testid="install-command" ref={commandText}>
            {command.text}
          </pre>
          <div className="row">
            <button type="button" onClick={() => void copy()}>
              {copied === "yes" ? "Copied" : "Copy command"}
            </button>
            <span role="status" className={copied === "no" ? "bad" : "muted"}>
              {copied === "yes" && "Copied to the clipboard."}
              {copied === "no" &&
                "Your browser blocked the copy. The command is selected: press Ctrl+C, or Cmd+C on a Mac."}
            </span>
          </div>
          <p className="muted">
            The last three options set what the server allows. It starts read-only: IBRAMENU can look but can't change anything. Change an option to <code>off</code> before you run the command and IBRAMENU can't even see that part. After that, only root on that server can change it.
          </p>
          <p className="muted">
            The command checks the key of this IBRAMENU ({port.pin}) before it downloads or sends anything, so it only ever talks to this server.
          </p>
        </>
      )}
    </section>
  );
}
