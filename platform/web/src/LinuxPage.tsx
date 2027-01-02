import { AllowCommand, agentProgram } from "./Allow";
import { noteAddress, numberAt, parts, useArrival } from "./address";
import { PageHead } from "./PageHead";
import { PageLink } from "./PageLink";
import { AgentUpdates, agentsUnderWay } from "./AgentUpdates";
import { useCan } from "./Role";
import { useCallback, useContext, useEffect, useRef, useState } from "react";
import { ForgetGuestLink, GuestLinkQuestion } from "./GuestLink";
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

  // A patch run or an update of the agents is followed more closely while it is under way.
  const patching = patchUnderWay(servers?.patchRun) || agentsUnderWay(servers?.agentRun);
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
            Not available in the demo. In your own IBRAMENU, this gives you one command that adds a server.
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
      {!servers && !problem && <p role="status" className="working">Loading…</p>}
      {servers && <AgentUpdates hosts={servers.hosts} run={servers.agentRun} onChanged={load} />}
      {servers && servers.hosts.length > 0 && (
        <ul className="cards servers">
          {servers.hosts.map((host) => (
            <HostCard key={host.id} host={host} port={servers.agentPort} updatingAgents={agentsUnderWay(servers.agentRun)} onRemoved={load} />
          ))}
        </ul>
      )}
      {servers && <PatchRunPanel hosts={servers.hosts} run={servers.patchRun} onChanged={load} />}
    </>
  );
}

const levelWords: Record<Level, string> = { off: "off", "read-only": "read-only", manage: "manage" };

function HostCard({
  host,
  port,
  updatingAgents,
  onRemoved,
}: {
  host: Host;
  port?: AgentPort;
  updatingAgents: boolean;
  onRemoved: () => Promise<void>;
}) {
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
  const agentJobs = useHostJobs(host.id, () => void onRemoved());
  const power = usePower(host, can.operate, agentJobs, onRemoved);
  const diskFull = !!facts && facts.diskTotal > 0 && facts.diskUsed / facts.diskTotal >= 0.9;
  // The root file system has its own line, from facts that every agent sends.
  const otherDisks = (facts?.disks ?? []).filter((disk) => disk.mount !== "/" && disk.total > 0);
  const fewFiles = (facts?.disks ?? []).filter((disk) => !!disk.files && (disk.filesUsed ?? 0) / disk.files >= 0.9);
  // While a reboot runs and just after it, the server's last report is from before it.
  const needsReboot = !!facts?.rebootRequired && !power.rebooting;
  // The server works out whether a newer agent is at hand, and how this server gets it.
  const newer = host.connected ? host.agentUpdate : undefined;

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
      {/* Right under the Power button, which is what the person pressed. */}
      {power.status}
      {power.question}
      {host.connected ? (
        <p className="good">Connected{host.agentVersion ? `, agent ${host.agentVersion}` : ""}</p>
      ) : (
        <p className="bad">
          {host.lastSeen
            ? `Offline since ${formatTime(host.lastSeen)}`
            : "Waiting for the agent to connect (up to a minute)"}
        </p>
      )}
      {host.agentNote && <p className="bad">{host.agentNote}</p>}
      {host.twoMachines && (
        <p className="bad">
          Two machines are using this server's key, such as a clone or a backup restored beside the original. Changes are paused, because they could land on
          either. On the copy, run <code className="wrap">{agentProgram} uninstall</code> as root, then add it as a server of its own. This clears a few minutes after.
        </p>
      )}
      {host.policyProblem && (
        <p className="bad">
          This server's policy file can't be used, so everything is off: {host.policyProblem}. Fix the file on the server, or write a new one as root with{" "}
          <AllowCommand change="--replace system=read-only services=read-only docker=read-only" />.
        </p>
      )}
      {newer && (
        <p>
          Agent {newer.version} available.{" "}
          {newer.way === "by-hand" ? (
            <span className="muted">This agent is from a code build, so it can't update itself. Replace it once by hand: see the top of this page.</span>
          ) : !can.admin ? (
            <span className="muted">An administrator can update it.</span>
          ) : newer.way === "button" ? (
            !updatingAgents && (
              <button type="button" aria-label={`Update agent on ${host.name}`} aria-disabled={agentJobs.busy} onClick={() => !agentJobs.busy && void update()}>
                Update agent
              </button>
            )
          ) : (
            <span className="muted">
              To update from here, set "system" to "manage" in /etc/ibramenu-agent/policy.json on that server, as root. From this version on,{" "}
              <AllowCommand change="system=manage" /> does the same.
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
            {otherDisks.map((disk) => (
              <Tile key={disk.mount} name={`Disk at ${disk.mount}`} value={formatUse(disk.used, disk.total)} part={disk.used / disk.total} />
            ))}
            <Tile name="Load" value={`${facts.load1.toFixed(2)} on ${facts.cpus} ${facts.cpus === 1 ? "CPU" : "CPUs"}`} />
            <Tile name="Uptime" value={formatUptime(facts.uptimeSeconds) || "Just started"} />
          </dl>
          {(needsReboot || diskFull || otherDisks.some((disk) => disk.used / disk.total >= 0.9) || fewFiles.length > 0) && (
            <p className="notes needs-reboot">
              {needsReboot && (
                <span className="note bad" title="An installed update needs a reboot to take effect.">
                  Reboot needed
                </span>
              )}
              {diskFull && <span className="note bad">Disk {formatPart(facts.diskUsed / facts.diskTotal)} full</span>}
              {otherDisks
                .filter((disk) => disk.used / disk.total >= 0.9)
                .map((disk) => (
                  <span key={disk.mount} className="note bad">
                    Disk at {disk.mount} {formatPart(disk.used / disk.total)} full
                  </span>
                ))}
              {fewFiles.map((disk) => (
                <span key={disk.mount} className="note bad" title="A disk has room for a set number of files. When they run out, new files fail even with space free.">
                  Disk at {disk.mount} is almost out of room for files
                </span>
              ))}
              {needsReboot && power.actions.includes("reboot") && (
                <button type="button" aria-label={`Reboot now: ${host.name}`} aria-disabled={power.busy} onClick={() => power.ask("reboot")}>
                  Reboot now
                </button>
              )}
            </p>
          )}
          {needsReboot && can.operate && host.connected && !power.actions.includes("reboot") && (
            <p className="muted">
              {host.guest ? (
                "To reboot it from here, turn on actions for its Proxmox server."
              ) : (
                <>
                  To reboot it from here, run <AllowCommand change="system=manage" /> on that server, as root.
                </>
              )}
            </p>
          )}
        </>
      )}
      {!facts && limits?.system === "off" && (
        <p className="muted">System access is off on this server.</p>
      )}
      {host.problem && <p className="bad">Couldn't read its system: {host.problem}</p>}
      {host.guest && (
        <p className="muted">
          <PageLink to={`/proxmox/${host.guest.connectionId}/${host.guest.id}`}>
            Proxmox {host.guest.kind === "vm" ? "VM" : "container"} {host.guest.id}
            {host.guest.name && host.guest.name !== host.name ? ` (${host.guest.name})` : ""}
          </PageLink>{" "}
          on node {host.guest.node}
        </p>
      )}
      <GuestLinkQuestion host={host} onAnswered={onRemoved} />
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
          {can.admin && host.guest && <ForgetGuestLink host={host} onForgotten={onRemoved} />}
          {limits && (
            <p className="muted">
              Access: system {levelWords[limits.system]}, services {levelWords[limits.services]}, Docker{" "}
              {levelWords[limits.docker]}. Set on the server, as root, for example with <AllowCommand change="docker=manage" />.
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
          <DockerPanel
            id={host.id}
            name={host.name}
            canManage={limits?.docker === "manage"}
            offer={can.admin && port ? <InstallDocker port={port} manages={limits?.docker === "manage"} /> : undefined}
          />
        </div>
      )}
      {asking && (
        <div className="opened asking">
          <p>
            <strong>Remove {host.name}?</strong> Nothing changes on the server. To uninstall the agent too, run this there as root:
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
export function installCommand(address: string, pin: string, code: string, docker = false): string {
  const server = quote(address);
  return (
    `curl -fsSk --pinnedpubkey ${quote(pin)} ${server}/agent/v1/install.sh | $(command -v sudo) sh -s -- ` +
    `--server ${server} --pin ${quote(pin)} --code ${quote(code)} ` +
    (docker ? "--system read-only --services read-only --docker manage --with-docker" : "--system read-only --services read-only --docker read-only")
  );
}

/** The command that installs Docker on a server that already has the agent. */
export function dockerCommand(address: string, pin: string): string {
  return `curl -fsSk --pinnedpubkey ${quote(pin)} ${quote(address)}/agent/v1/install.sh | $(command -v sudo) sh -s -- --only-docker`;
}

/** Offers the command that installs Docker, on a server that has none. */
function InstallDocker({ port, manages }: { port: AgentPort; manages: boolean }) {
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const commandText = useRef<HTMLPreElement>(null);
  const address = agentAddress(window.location.hostname, port.port);
  if (!address) return null;
  const text = dockerCommand(address, port.pin);

  async function copy() {
    if (await copyText(text)) {
      setCopied("yes");
      return;
    }
    selectText(commandText.current);
    setCopied("no");
  }

  return (
    <div className="setup">
      <p>
        To install it, run this on the server as root, or with <code>sudo</code>. It installs Docker Engine and Compose from Docker's official repository. For Debian and
        Ubuntu.
      </p>
      <pre className="wrap" data-testid="docker-command" ref={commandText}>
        {text}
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
      <p className="muted">
        If the server reaches this IBRAMENU under another address, replace {new URL(address).hostname} in the command.
        {!manages && (
          <>
            {" "}
            To install apps from here afterwards, also run <AllowCommand change="docker=manage" /> on the server, as root.
          </>
        )}
      </p>
    </div>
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
  const [made, setMade] = useState<{ address: string; code: string; expiresAt: number }>();
  const [docker, setDocker] = useState(false);
  // The tick box changes the command without a new code.
  const command = made && port ? { text: installCommand(made.address, port.pin, made.code, docker), expiresAt: made.expiresAt } : undefined;
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const commandText = useRef<HTMLPreElement>(null);

  if (!port) {
    return (
      <section aria-labelledby="add-host-heading">
        <h2 id="add-host-heading">Add a Linux server</h2>
        <p>
          The agent port is off, so servers can't be added. Turn it on by removing <code>IBRAMENU_AGENT_LISTEN=off</code>.
        </p>
      </section>
    );
  }

  async function make(values: FormData) {
    const address = agentAddress(String(values.get("agentAddress")), port!.port);
    if (!address) throw new Error("Enter the hostname or IP address of this IBRAMENU server, such as 192.0.2.20.");
    const { code, expiresAt } = await newHostCode();
    setCopied("");
    setMade({ address, code, expiresAt });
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
        One command installs a small agent on the server. It connects out to IBRAMENU, so no ports need opening. For Debian and Ubuntu.
      </p>
      {port.architectures.length === 0 && (
        <p className="bad">
          No agent binaries found, so the command will fail. See "Linux servers" in the guide.
        </p>
      )}
      <Form button={command ? "Generate a new command" : "Show the command"} onSend={make}>
        <Field
          name="agentAddress"
          label="IBRAMENU address, as seen from the server"
          hint={`Hostname or IP. The server must be able to reach port ${port.port}.`}
          defaultValue={window.location.hostname}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
        <label>
          <input type="checkbox" checked={docker} onChange={(event) => setDocker(event.target.checked)} /> Also install Docker, ready for apps
        </label>
      </Form>
      {command && (
        <>
          <p>
            Run this on the server as root, or with <code>sudo</code>. Single use, valid until {formatTime(command.expiresAt)}.
          </p>
          <pre className="wrap" data-testid="install-command" ref={commandText}>
            {command.text}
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
          <details className="more">
            <summary>What this command allows</summary>
            <p className="muted">
              <code>--system</code>, <code>--services</code> and <code>--docker</code> set IBRAMENU's access: <code>read-only</code> (the default), <code>manage</code> or{" "}
              <code>off</code>. Edit them before you run it. Afterwards only root on the server can change them.
            </p>
            {docker && (
              <p className="muted">
                <code>--with-docker</code> installs Docker Engine and Compose from Docker's official repository, unless the server has them already. With{" "}
                <code>--docker manage</code>, you can then install apps on it from the Apps page.
              </p>
            )}
            <p className="muted">
              The command verifies this IBRAMENU's key ({port.pin}) before it downloads or sends anything.
            </p>
          </details>
        </>
      )}
    </section>
  );
}
