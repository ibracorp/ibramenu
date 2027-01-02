import { AppPicker, memoryWords, whyNotInSet } from "./AppPicker";
import { SetItems } from "./AppsPage";
import { ReachNote } from "./Reach";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useCan } from "./Role";
import {
  getCatalogueAndBundles,
  getCreateOptions,
  addressCreateRun,
  getCreateRuns,
  keepCreateRun,
  listProxmox,
  removeCreateRun,
  removeCreateToken,
  retryCreateRun,
  stopCreateRun,
  setCreateToken,
  startCreateRun,
  type Bundle,
  type CatalogueApp,
  type Connection,
  type CreateNode,
  type CreateOptions,
  type CreateRun,
  type CreateSetup,
  type CreateStep,
  type GuestSpec,
} from "./api";
import { Field, Form } from "./Form";
import { Question } from "./Question";
import { formatBytes, formatTime } from "./format";
import { agentAddress } from "./LinuxPage";
import { PageLink } from "./PageLink";
import { TemplateDownload } from "./TemplateDownload";

const checkEvery = 2_000; // milliseconds, while a run is under way

const rights =
  "VM.Allocate VM.Clone VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options " +
  "VM.Config.Cloudinit VM.PowerMgmt VM.Backup VM.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use";

const underWay = (run: CreateRun) => run.state === "running" || run.state === "removing";
const kindWord = (kind: CreateRun["kind"]) => (kind === "vm" ? "virtual machine" : "container");

/** Creates new virtual machines and containers on connected Proxmox servers. */
export function CreatePage() {
  const can = useCan();
  if (!can.admin) {
    return (
      <>
        <h1>Create</h1>
        <p className="empty">Creating containers and virtual machines is for administrators.</p>
      </>
    );
  }
  return <CreateForAdmin />;
}

function CreateForAdmin() {
  const [connections, setConnections] = useState<Connection[]>();
  const [runs, setRuns] = useState<CreateRun[]>();
  const [setupPort, setSetupPort] = useState<string>();
  const [problem, setProblem] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const list = await listProxmox(signal);
      const latest = await getCreateRuns(signal);
      if (signal?.aborted) return;
      setConnections(list);
      setRuns(latest.runs);
      setSetupPort(latest.setupPort);
      setProblem("");
    } catch (error) {
      if (!signal?.aborted) setProblem((error as Error).message);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const refresh = useCallback(async () => {
    try {
      setRuns((await getCreateRuns()).runs);
      setProblem("");
    } catch (error) {
      setProblem((error as Error).message);
    }
  }, []);

  /** Shows a run as the server just answered it, before the list is read again. */
  const changed = useCallback((run: CreateRun) => {
    setRuns((before) => [run, ...(before ?? []).filter((other) => other.id !== run.id)].sort((a, b) => b.id - a.id));
  }, []);

  const busy = runs?.some(underWay) ?? false;
  useEffect(() => {
    if (!busy) return;
    const timer = setInterval(() => void refresh(), checkEvery);
    return () => clearInterval(timer);
  }, [busy, refresh]);

  const connected = connections?.filter((connection) => connection.version) ?? [];

  return (
    <>
      <h1>Create a server</h1>
      <p>
        Create a container or virtual machine on a Proxmox server, step by step. If a step fails it stops there, and nothing is removed unless you say so.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!connections && !problem && <p role="status" className="working">Loading…</p>}
      {connections && connected.length === 0 && (
        <p className="empty">
          {connections.length === 0
            ? "No Proxmox servers connected yet. Connect one on the Proxmox page first."
            : "None of your Proxmox servers are responding right now. The Proxmox page shows why."}
        </p>
      )}
      {connected.length > 0 && (
        <ul className="cards">
          {connected.map((connection) => (
            <ConnectionCard
              key={connection.id}
              connection={connection}
              setupPort={setupPort}
              onChanged={load}
              onStarted={changed}
            />
          ))}
        </ul>
      )}
      {runs && runs.length > 0 && (
        <div role="group" aria-labelledby="runs-heading">
          <h2 id="runs-heading">Latest runs</h2>
          <ul className="cards">
            {runs.map((run) => (
              <RunCard key={run.id} run={run} onChanged={changed} />
            ))}
          </ul>
        </div>
      )}
    </>
  );
}

interface CardProps {
  connection: Connection;
  setupPort?: string;
  onChanged: () => Promise<void>;
  onStarted: (run: CreateRun) => void;
}

function ConnectionCard({ connection, setupPort, onChanged, onStarted }: CardProps) {
  const [open, setOpen] = useState<"token" | "form">();
  const [problem, setProblem] = useState("");
  const name = connection.address.replace("https://", "");

  async function turnOff() {
    try {
      await removeCreateToken(connection.id);
      setOpen(undefined);
      await onChanged();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <li>
      <div className="row">
        <strong>{name}</strong>
        {connection.createTokenId && (
          <button
            type="button"
            aria-expanded={open === "form"}
            aria-label={`Create a server on ${name}`}
            onClick={() => setOpen(open === "form" ? undefined : "form")}
          >
            Create a server
          </button>
        )}
      </div>
      <div className="row">
        <p className="muted grow">
          {connection.createTokenId
            ? `Creating is on, with token ${connection.createTokenId}.`
            : "Creating is off: IBRAMENU can't create new guests on this server."}
        </p>
        {connection.createTokenId ? (
          <button type="button" className="quiet" aria-label={`Turn off creating for ${name}`} onClick={() => void turnOff()}>
            Turn off creating
          </button>
        ) : (
          <button
            type="button"
            aria-expanded={open === "token"}
            aria-label={`Turn on creating for ${name}`}
            onClick={() => setOpen(open === "token" ? undefined : "token")}
          >
            Turn on creating
          </button>
        )}
      </div>
      {open === "token" && !connection.createTokenId && (
        <CreateToken
          id={connection.id}
          onCancel={() => setOpen(undefined)}
          onSaved={async () => {
            setOpen(undefined);
            await onChanged();
          }}
        />
      )}
      {open === "form" && connection.createTokenId && (
        <CreateForm
          connection={connection}
          setupPort={setupPort}
          onCancel={() => setOpen(undefined)}
          onStarted={(run) => {
            setOpen(undefined);
            onStarted(run);
          }}
        />
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </li>
  );
}

interface TokenProps {
  id: number;
  onSaved: () => Promise<void>;
  onCancel: () => void;
}

/** Asks for the third token, which lets IBRAMENU create guests. */
function CreateToken({ id, onSaved, onCancel }: TokenProps) {
  // The token is kept while the person confirms its rights.
  const [typed, setTyped] = useState<{ tokenId: string; secret: string }>();
  const [more, setMore] = useState<string[]>();

  async function save(tokenId: string, secret: string, allowMore?: boolean) {
    const answer = await setCreateToken(id, tokenId, secret, allowMore);
    if (answer.state === "saved") {
      await onSaved();
    } else {
      setTyped({ tokenId, secret });
      setMore(answer.rights);
    }
  }

  const cancel = (
    <button type="button" onClick={onCancel}>
      Cancel
    </button>
  );

  if (more && typed) {
    return (
      <Form button="Use it anyway" onSend={() => save(typed.tokenId, typed.secret, true)} extra={cancel}>
        <p>
          <strong>This token can do more than IBRAMENU needs.</strong> A more limited token is safer if it ever leaks. Beyond what creating needs, it has:
        </p>
        <p>
          <code className="wrap">{more.join(", ")}</code>
        </p>
      </Form>
    );
  }

  return (
    <Form
      button="Turn on creating"
      onSend={(values) => save(String(values.get(`createTokenId-${id}`)), String(values.get(`createSecret-${id}`)))}
      extra={cancel}
    >
      <p>
        Creating guests uses its own token, because it needs more privileges. It's optional: everything else works without it.
      </p>
      <p>
        The quick way is on the Proxmox page: press "Change permissions" on this server, and one command sets up the
        account and the token for you.
      </p>
      <p>
        <strong>What this token can do.</strong> In Proxmox, a token that can create guests can also delete them (both are VM.Allocate). IBRAMENU only deletes a guest that one of its own runs created, when you ask and confirm with your password.
      </p>
      <p>
        The same token restores backups as new guests. That needs VM.Backup, which also allows deleting backups. IBRAMENU never deletes a backup.
      </p>
      <Field
        name={`createTokenId-${id}`}
        label="Create token ID"
        hint="For example ibramenu-create@pve!create."
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
      />
      <Field
        name={`createSecret-${id}`}
        label="Create token secret"
        hint="IBRAMENU saves it encrypted and never shows it again."
        type="password"
        autoComplete="off"
      />
      <details>
        <summary>How do I create this token?</summary>
        <p>
          Run these on the Proxmox server as root. The last one prints the secret.
        </p>
        <pre>
          {`pveum role add IbramenuCreate --privs "${rights}"\n` +
            "pveum user add ibramenu-create@pve\n" +
            "pveum acl modify /vms --users ibramenu-create@pve --roles IbramenuCreate\n" +
            "pveum acl modify /storage --users ibramenu-create@pve --roles IbramenuCreate\n" +
            "pveum acl modify /sdn/zones --users ibramenu-create@pve --roles IbramenuCreate\n" +
            "pveum user token add ibramenu-create@pve create --privsep 0"}
        </pre>
        <p>
          <code>/vms</code> lets it create guests and clone your templates. <code>/storage</code> lets it use space
          for their disks, and <code>/sdn/zones</code> lets it attach them to your networks. To limit it, use narrower
          paths, such as <code>/storage/local-lvm</code> for one storage or <code>/sdn/zones/localnetwork/vmbr0</code>{" "}
          for one network. If a privilege is missing, the step that needs it fails and tells you which one.
        </p>
      </details>
    </Form>
  );
}

interface FormProps {
  connection: Connection;
  /** The port agents call. Without it, a new server cannot be set up. */
  setupPort?: string;
  onStarted: (run: CreateRun) => void;
  onCancel: () => void;
}

interface Typed {
  kind: GuestSpec["kind"];
  node: string;
  template: string;
  storage: string;
  bridge: string;
  id: string;
  name: string;
  cores: string;
  memory: string;
  disk: string;
  network: "dhcp" | "fixed";
  address: string;
  gateway: string;
  dns: string;
  login: string;
  sshKey: string;
  password: string;
  onBoot: boolean;
  /** Virtual machines only: the QEMU guest agent setting in Proxmox. */
  guestAgent: boolean;
  /** What to do on the server once it runs. */
  setup: "none" | CreateSetup["level"];
  docker: boolean;
  /** The IDs of the apps to install once Docker is there. */
  apps: string[];
  server: string;
}

/** An IPv4 address as a number, or nothing when it isn't one. */
function ipv4(text: string): number | undefined {
  const parts = text.split(".");
  if (parts.length !== 4 || parts.some((part) => !/^(0|[1-9][0-9]{0,2})$/.test(part) || Number(part) > 255)) return undefined;
  return parts.reduce((sum, part) => sum * 256 + Number(part), 0);
}

/** What a rule needs to know about the node and the template. */
interface Around {
  cpus?: number;
  maxMemoryMb?: number;
  templateDiskGb?: number;
  setupPort?: string;
}

const whole = (text: string) => (/^[0-9]+$/.test(text.trim()) ? Number(text.trim()) : NaN);

/**
 * What is wrong with one field, in the server's own words where it has them, so that the person
 * reads it under the field and not on the next screen. An empty field says nothing here: the
 * browser asks for the ones that are needed. The server checks everything again.
 */
export function fieldProblem(name: keyof Typed, typed: Typed, around: Around): string | undefined {
  const text = String(typed[name]).trim();
  if (name === "setup") {
    const file = typed.template.slice(typed.template.lastIndexOf("/") + 1);
    return typed.kind === "container" && typed.setup !== "none" && around.setupPort && typed.template && !/^(debian|ubuntu)-/.test(file)
      ? "IBRAMENU can only set up a server that runs Debian or Ubuntu, and this template is another system. Choose a Debian or Ubuntu template, or choose \"Just create it\"."
      : undefined;
  }
  if (!text) return undefined;
  switch (name) {
    case "name":
      return /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(text)
        ? undefined
        : "The name can be up to 63 lowercase letters, digits and dashes, and must start and end with a letter or digit.";
    case "id": {
      const id = whole(text);
      return id >= 100 && id <= 999999999 ? undefined : "The ID must be a number from 100 to 999999999.";
    }
    case "cores": {
      const cores = whole(text);
      return cores >= 1 && cores <= Math.max(1, around.cpus ?? cores)
        ? undefined
        : around.cpus
          ? `CPU cores must be between 1 and ${around.cpus}, the number this node has.`
          : "CPU cores must be 1 or more.";
    }
    case "memory": {
      const memory = whole(text);
      return memory >= 128 && !(around.maxMemoryMb && memory > around.maxMemoryMb)
        ? undefined
        : around.maxMemoryMb
          ? `Memory must be between 128 MB and ${around.maxMemoryMb} MB, which is what this node has.`
          : "Memory must be 128 MB or more.";
    }
    case "disk": {
      const disk = whole(text);
      if (!(disk >= 2 && disk <= 4096)) return "Disk size must be between 2 and 4096 GB.";
      return around.templateDiskGb && disk < around.templateDiskGb
        ? `The disk can't be smaller than the template's disk, which is ${around.templateDiskGb} GB.`
        : undefined;
    }
    case "address": {
      if (typed.network !== "fixed") return undefined;
      const [address = "", size, ...rest] = text.split("/");
      if (ipv4(address) === undefined || rest.length > 0) return "Enter an address in CIDR form, such as 192.0.2.50/24.";
      if (size === undefined) return `Add the size of the network after the address. On most home networks that is /24, so ${address}/24.`;
      return /^[0-9]{1,2}$/.test(size) && Number(size) >= 8 && Number(size) <= 30
        ? undefined
        : "The number after the slash must be from 8 to 30. On most home networks it is 24.";
    }
    case "gateway": {
      if (typed.network !== "fixed") return undefined;
      const gateway = ipv4(text);
      if (gateway === undefined) return "Enter the gateway address, such as 192.0.2.1.";
      const [address, size] = typed.address.trim().split("/");
      const own = ipv4(address ?? "");
      const bits = Number(size);
      if (own === undefined || !/^[0-9]{1,2}$/.test(size ?? "") || bits < 8 || bits > 30) return undefined; // said under the address
      if (gateway === own) return "The gateway can't be the server's own address. It's usually your router's address.";
      const block = 2 ** (32 - bits);
      return Math.floor(gateway / block) === Math.floor(own / block)
        ? undefined
        : "The gateway must be on the same network as the address above.";
    }
    case "dns":
      return ipv4(text) === undefined ? "Enter a single DNS server address, such as 192.0.2.1, or leave it empty." : undefined;
    case "login":
      if (typed.kind !== "vm") return undefined;
      return /^[a-z][a-z0-9_-]{0,31}$/.test(text) && text !== "root"
        ? undefined
        : "The username can be up to 32 lowercase letters, digits, dashes and underscores, must start with a letter, and can't be root.";
    case "sshKey":
      if (/\bPRIVATE KEY\b/.test(text)) return "That is a private key, which must stay on your computer. Paste the public one, from the file ending in .pub.";
      return /^(ssh-(ed25519|rsa)|ecdsa-sha2-[a-z0-9-]+|sk-[a-z0-9@.-]+) +[A-Za-z0-9+/]+={0,3}( +[^\r\n]*)?$/.test(text)
        ? undefined
        : "That isn't a public SSH key. It should be a single line starting with ssh-ed25519, ssh-rsa or ecdsa-, from a file such as id_ed25519.pub or id_rsa.pub.";
    case "password": {
      const length = [...typed.password].length;
      return length >= 12 && length <= 64 && ![...typed.password].some((c) => c < " " || c === "\u007f")
        ? undefined
        : "A console password must be 12 to 64 characters, with no line breaks. Leave it empty if you don't want one.";
    }
    case "server":
      if (!around.setupPort || typed.setup === "none") return undefined;
      return agentAddress(text, around.setupPort)
        ? undefined
        : "Enter the address of this IBRAMENU as seen from the new server: a hostname or IP address, such as 192.0.2.10.";
    default:
      return undefined;
  }
}

/** The fields with a rule, in the order of the form. */
const ruled: (keyof Typed)[] = ["name", "id", "cores", "memory", "disk", "address", "gateway", "dns", "login", "sshKey", "password", "setup", "server"];

/** A guest to create, and what to do on it afterwards. */
interface Review {
  spec: GuestSpec;
  setup?: CreateSetup;
}

/** The choices that fit a kind of guest on a node. */
function choices(node: CreateNode | undefined, kind: GuestSpec["kind"]) {
  const templates =
    kind === "vm"
      ? (node?.vmTemplates ?? []).map((t) => ({
          value: String(t.id),
          label: `${t.name || "Template"} (${t.id})${t.cloudInit ? "" : ", no Cloud-Init drive"}`,
          usable: t.cloudInit,
        }))
      : (node?.containerTemplates ?? []).map((t) => ({ value: t.volume, label: t.name, usable: true }));
  return { templates, storage: (kind === "vm" ? node?.vmStorage : node?.containerStorage) ?? [] };
}

/** The commands that make a template for virtual machines from Debian's cloud image. */
const templateCommands = (storage: string, bridge: string) =>
  [
    "wget https://cloud.debian.org/images/cloud/trixie/latest/debian-13-genericcloud-amd64.qcow2",
    `qm create 9000 --name debian-13-template --memory 2048 --cores 2 --net0 virtio,bridge=${bridge} --scsihw virtio-scsi-single`,
    `qm set 9000 --scsi0 ${storage}:0,import-from=$PWD/debian-13-genericcloud-amd64.qcow2`,
    `qm set 9000 --ide2 ${storage}:cloudinit --boot order=scsi0 --serial0 socket --vga serial0`,
    "qm template 9000",
  ].join("\n");

/** The guided form for one new guest. */
function CreateForm({ connection, setupPort, onStarted, onCancel }: FormProps) {
  const [options, setOptions] = useState<CreateOptions>();
  const [problem, setProblem] = useState("");
  const [typed, setTyped] = useState<Typed>();
  const [review, setReview] = useState<Review>();
  const [sending, setSending] = useState(false);
  const [keyHelp, setKeyHelp] = useState(false);
  const [templateHelp, setTemplateHelp] = useState(false);
  const [downloading, setDownloading] = useState(false);
  // A field says what is wrong once the person has left it, and every field does after "Review".
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set());
  const [pressed, setPressed] = useState(false);
  // The apps that can be installed on the new server. Without them the form works as before.
  const [known, setKnown] = useState<{ apps: CatalogueApp[]; bundles: Bundle[] }>();
  // They are fetched once Docker is ticked, which is when they can be chosen.
  const wantsApps = Boolean(typed?.docker);
  useEffect(() => {
    if (!wantsApps) return;
    const controller = new AbortController();
    getCatalogueAndBundles(controller.signal)
      .then((answer) => !controller.signal.aborted && setKnown(answer))
      .catch(() => undefined);
    return () => controller.abort();
  }, [wantsApps]);
  const field = (name: string) => `create-${name}-${connection.id}`;

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const answer = await getCreateOptions(connection.id, controller.signal);
        if (controller.signal.aborted) return;
        setOptions(answer);
        const node = answer.nodes[0];
        const first = choices(node, "container");
        setTyped({
          kind: "container",
          node: node?.name ?? "",
          template: first.templates[0]?.value ?? "",
          storage: first.storage[0]?.name ?? "",
          bridge: node?.bridges[0] ?? "",
          id: answer.nextId > 0 ? String(answer.nextId) : "",
          name: "",
          cores: "2",
          memory: "2048",
          disk: "16",
          network: "dhcp",
          address: "",
          gateway: "",
          dns: "",
          login: "",
          sshKey: "",
          password: "",
          onBoot: true,
          guestAgent: true,
          setup: setupPort ? "manage" : "none",
          docker: false,
          apps: [],
          server: window.location.hostname,
        });
      } catch (error) {
        if (!controller.signal.aborted) setProblem((error as Error).message);
      }
    })();
    return () => controller.abort();
    // The port does not change while the form is open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connection.id]);

  if (problem) {
    return (
      <p role="alert" className="bad">
        {problem}
      </p>
    );
  }
  if (!options || !typed) return <p role="status" className="working">Loading templates and storage from Proxmox…</p>;
  if (options.nodes.length === 0) return <p className="empty">None of this server's nodes are online.</p>;

  const node = options.nodes.find((n) => n.name === typed.node);
  const { templates, storage } = choices(node, typed.kind);
  const vmTemplate = typed.kind === "vm" ? node?.vmTemplates.find((t) => String(t.id) === typed.template) : undefined;

  const usable = templates.some((t) => t.usable);
  const around: Around = { cpus: node?.cpus, maxMemoryMb: node?.maxMemoryMb, templateDiskGb: vmTemplate?.diskGb, setupPort };
  const wrong = (name: keyof Typed) => (pressed || left.has(name) || name === "setup" ? fieldProblem(name, typed, around) : undefined);
  const set = (change: Partial<Typed>) => setTyped({ ...typed, ...change });
  /** Another kind or node has other templates and storage. */
  function move(kind: GuestSpec["kind"], nodeName: string) {
    const next = options?.nodes.find((n) => n.name === nodeName);
    const fit = choices(next, kind);
    const template = fit.templates.find((t) => t.usable) ?? fit.templates[0];
    const from = kind === "vm" ? next?.vmTemplates.find((t) => String(t.id) === template?.value) : undefined;
    set({
      kind,
      node: nodeName,
      template: template?.value ?? "",
      storage: fit.storage[0]?.name ?? "",
      bridge: next?.bridges.includes(typed!.bridge) ? typed!.bridge : (next?.bridges[0] ?? ""),
      disk: from ? String(Math.max(from.diskGb, Number(typed!.disk) || 0)) : typed!.disk,
    });
  }

  const select = (name: keyof Typed, label: string, list: ReactNode, hint?: ReactNode) => (
    <div className="field">
      <label htmlFor={field(name)}>{label}</label>
      <select
        id={field(name)}
        value={String(typed[name])}
        aria-describedby={[wrong(name) ? field(`${name}-problem`) : "", hint ? field(`${name}-hint`) : ""].filter(Boolean).join(" ") || undefined}
        aria-invalid={wrong(name) ? true : undefined}
        onChange={(event) => {
          if (name === "kind") move(event.target.value as GuestSpec["kind"], typed.node);
          else if (name === "node") move(typed.kind, event.target.value);
          else set({ [name]: event.target.value });
        }}
      >
        {list}
      </select>
      {wrong(name) && (
        <p id={field(`${name}-problem`)} className="bad" role="alert">
          {wrong(name)}
        </p>
      )}
      {hint && (
        <p id={field(`${name}-hint`)} className="muted">
          {hint}
        </p>
      )}
    </div>
  );
  const input = (name: keyof Typed, label: string, hint?: ReactNode, more?: object) => (
    <Field
      name={field(name)}
      label={label}
      hint={hint}
      problem={wrong(name)}
      value={String(typed[name])}
      onChange={(event) => set({ [name]: event.target.value })}
      onBlur={() => left.has(name) || setLeft(new Set(left).add(name))}
      autoComplete="off"
      autoCapitalize="none"
      spellCheck={false}
      {...more}
    />
  );
  const number = { inputMode: "numeric", pattern: "[0-9]+" };

  async function check() {
    const first = ruled.find((name) => fieldProblem(name, typed!, around));
    if (first) {
      setPressed(true);
      document.getElementById(field(first))?.focus();
      throw new Error("Some fields above need a change first. Each one says what to change.");
    }
    const spec: GuestSpec = {
      kind: typed!.kind,
      node: typed!.node,
      id: Number(typed!.id),
      name: typed!.name.trim(),
      template: typed!.template,
      storage: typed!.storage,
      diskGb: Number(typed!.disk),
      cores: Number(typed!.cores),
      memoryMb: Number(typed!.memory),
      bridge: typed!.bridge,
      address: typed!.network === "dhcp" ? "dhcp" : typed!.address.trim(),
      gateway: typed!.network === "dhcp" ? undefined : typed!.gateway.trim(),
      dns: typed!.dns.trim() || undefined,
      login: typed!.kind === "vm" ? typed!.login.trim() : undefined,
      sshKey: typed!.sshKey.trim() || undefined,
      password: typed!.password || undefined,
      onBoot: typed!.onBoot,
      guestAgent: typed!.kind === "vm" ? typed!.guestAgent : undefined,
    };
    if (!spec.template) {
      throw new Error(
        spec.kind === "vm"
          ? "This node has no virtual machine template. Create one first: the steps are under \"How do I create a template?\"."
          : "This node has no container template. Download one first, with \"Download a template\" under Template.",
      );
    }
    if (!spec.storage) throw new Error("No storage on this node can hold disks for this type of guest.");
    if (!spec.bridge) throw new Error("This node has no network to attach the guest to.");
    let setup: CreateSetup | undefined;
    if (setupPort && typed!.setup !== "none") {
      const server = agentAddress(typed!.server, setupPort);
      if (!server) {
        throw new Error(
          "Enter the address of this IBRAMENU as seen from the new server: a hostname or IP address, such as 192.0.2.10.",
        );
      }
      const docker = typed!.setup === "manage" && typed!.docker;
      // Only apps that a new server can take, in the catalogue's order.
      const apps = docker ? (known?.apps ?? []).filter((app) => typed!.apps.includes(app.id) && !whyNotInSet(app)).map((app) => app.id) : [];
      setup = { level: typed!.setup, docker, server, ...(apps.length > 0 ? { apps } : {}) };
    }
    setReview({ spec, setup });
  }

  async function start() {
    if (!review || sending) return;
    setSending(true);
    try {
      onStarted(await startCreateRun(connection.id, review.spec, review.setup));
    } finally {
      setSending(false);
    }
  }

  if (review) {
    const { spec, setup } = review;
    const what = kindWord(spec.kind);
    return (
      <Form
        button={`Yes, create this ${what}`}
        onSend={start}
        extra={
          <button type="button" onClick={() => setReview(undefined)}>
            Back
          </button>
        }
      >
        <p>
          <strong>
            Create the {what} {spec.name} with ID {spec.id} on {spec.node}?
          </strong>
        </p>
        <p>
          {spec.cores} {spec.cores === 1 ? "core" : "cores"}, {spec.memoryMb} MB of memory and a disk of{" "}
          {spec.diskGb} GB on {spec.storage}. Network {spec.bridge},{" "}
          {spec.address === "dhcp" ? "address from DHCP" : `address ${spec.address}`}.{" "}
          {spec.onBoot ? "It starts when its node boots." : "It doesn't start when its node boots."}
        </p>
        <p>
          {spec.kind === "vm"
            ? `IBRAMENU clones the template, sets its size, network and login, resizes its disk and starts it. You sign in as ${spec.login} with your SSH key${spec.password ? ", or with the console password on its console in Proxmox" : ""}.` +
              (spec.guestAgent
                ? setup
                  ? " The QEMU guest agent is turned on in Proxmox, and installed during setup."
                  : " The QEMU guest agent is turned on in Proxmox. The template has to bring the agent itself, or you install it."
                : " The QEMU guest agent is turned off in Proxmox.")
            : `IBRAMENU creates the container from ${spec.template.split("/").pop()} and starts it. It's always an unprivileged container.` +
              (spec.sshKey
                ? ` You sign in as root with your SSH key${spec.password ? ", or with the console password on its console in Proxmox" : ""}.`
                : spec.password
                  ? " You sign in as root with the console password, on its console in Proxmox."
                  : " It has no password and no key, so the only way in is from the node's shell, with pct enter and its ID.")}
        </p>
        {setup ? (
          <>
            <p>
              Then IBRAMENU signs in to the new server once, with a key it generates just for this run, and installs its agent{setup.level === "manage" ? " so you can manage the server from here" : " so you can monitor the server from here"}
              {setup.docker ? ", and Docker with Compose from Docker's official repository" : ""}. The agent connects to {setup.server}. At the end the key is removed from the server and destroyed, and IBRAMENU checks whether a
              backup job covers the new server.
            </p>
            {setup.apps && setup.apps.length > 0 && (
              <p>
                Once Docker is ready, IBRAMENU installs {setup.apps.length === 1 ? "this app" : `these ${setup.apps.length} apps`} with default settings, one after the other:{" "}
                {setup.apps.map((id) => known?.apps.find((app) => app.id === id)?.name ?? id).join(", ")}. If one fails, the others still go ahead, and the run says which
                one and why.
              </p>
            )}
            {setup.apps && setup.apps.length > 0 && known && (
              <ReachNote
                address={spec.address === "dhcp" ? undefined : spec.address.replace(/\/.*$/, "")}
                noAddress={
                  spec.address === "dhcp"
                    ? `${spec.name} gets its address from your network, so IBRAMENU can't tell yet whether it can be reached from the internet. If it can, so can these apps, as soon as they start.`
                    : undefined
                }
                hostName={spec.name}
                apps={known.apps.filter((app) => setup.apps?.includes(app.id))}
              />
            )}
            {spec.kind === "vm" && spec.address === "dhcp" && (
              <p>
                <strong>You may be asked for the machine's address.</strong> Proxmox can't tell IBRAMENU which address DHCP gave a virtual machine unless the template has the QEMU guest agent. Without it, the run pauses once the machine has started and asks you. Setting a static address under Network avoids that.
              </p>
            )}
            {setup.docker && spec.kind === "container" && (
              <p>
                <strong>Docker in a container needs one setting that only root on the node can change.</strong> The run
                pauses before the container starts and shows you the command to run on the node.
              </p>
            )}
          </>
        ) : (
          <p>IBRAMENU just creates it. Nothing is installed on it.</p>
        )}
        <p className="muted">
          If a step fails, IBRAMENU stops there. What was created stays until you decide what to do with it.
        </p>
      </Form>
    );
  }

  return (
    <Form
      button="Review"
      onSend={check}
      extra={
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
      }
    >
      <h3>What to create</h3>
      {select(
        "kind",
        "Type",
        <>
          <option value="container">Container (LXC)</option>
          <option value="vm">Virtual machine</option>
        </>,
        typed.kind === "vm"
          ? "A virtual machine is a complete computer of its own. It's the recommended home for Docker."
          : "Lightweight and fast to start, because it shares the node's kernel. For Docker, a virtual machine is the safer choice: updates can break Docker in a container.",
      )}
      {options.nodes.length > 1 &&
        select(
          "node",
          "Node",
          options.nodes.map((n) => <option key={n.name}>{n.name}</option>),
        )}
      {node?.problem && <p className="bad">{node.problem}</p>}
      {select(
        "template",
        typed.kind === "vm" ? "Template to clone" : "Template",
        templates.length === 0 ? (
          <option value="">None on this node</option>
        ) : (
          templates.map((t) => (
            <option key={t.value} value={t.value} disabled={!t.usable}>
              {t.label}
            </option>
          ))
        ),
        typed.kind === "vm"
          ? "A virtual machine prepared once and cloned from then on. It needs a Cloud-Init drive, which gives each clone its name, address and key."
          : undefined,
      )}
      {vmTemplate && (vmTemplate.firewall || Boolean(vmTemplate.vlan)) && (
        <p className="muted">
          This template's network card{" "}
          {[vmTemplate.firewall && "has Proxmox's firewall turned on", vmTemplate.vlan && `is on VLAN ${vmTemplate.vlan}`]
            .filter(Boolean)
            .join(" and ")}
          . The new machine keeps that, on the network you choose below.
        </p>
      )}
      {typed.kind === "container" && node && (
        <>
          <button type="button" className="quiet" aria-expanded={downloading} onClick={() => setDownloading(!downloading)}>
            Download a template
          </button>
          {downloading && (
            <TemplateDownload
              key={node.name}
              id={connection.id}
              node={node.name}
              have={node.containerTemplates.map((t) => t.name)}
              onDone={async (volume) => {
                // The new template is in Proxmox's list now: read it again and select it.
                try {
                  setOptions(await getCreateOptions(connection.id));
                  setTyped((before) => (before && before.kind === "container" && before.node === node.name ? { ...before, template: volume } : before));
                } catch {
                  // The list above stays as it was. Opening the form again reads it.
                }
              }}
            />
          )}
        </>
      )}
      {typed.kind === "vm" && (
        <>
          <button type="button" className="quiet" aria-expanded={templateHelp || !usable} onClick={() => setTemplateHelp(!templateHelp)}>
            How do I create a template?
          </button>
          {(templateHelp || !usable) && (
            <div className="confirm">
              <p>
                {usable
                  ? "You create a template once, in Proxmox, and IBRAMENU clones it for every new virtual machine."
                  : "This node has no template to clone yet. Create one once in Proxmox, and IBRAMENU clones it for every new virtual machine."}{" "}
                Open the shell of node {typed.node} in Proxmox and run these five commands. They download the official Debian 13 cloud image and turn it into a template with a Cloud-Init drive.
              </p>
              <pre className="wrap">{templateCommands(typed.storage || "local-lvm", typed.bridge || "vmbr0")}</pre>
              <p>Three things may be different on your server:</p>
              <ul>
                <li>
                  <strong>9000</strong> is the template's ID, and appears five times. Use any free ID. A high number keeps templates separate from your servers.
                </li>
                <li>
                  <strong>{typed.storage || "local-lvm"}</strong> is the storage for its disk, and appears twice. It's the one selected under "Disk storage" below, so pick another there to change it here.
                </li>
                <li>
                  <strong>{typed.bridge || "vmbr0"}</strong> is the node's bridge, as selected under Network below.
                </li>
              </ul>
              <p>
                For Ubuntu, download a file that ends in -cloudimg-amd64.img from cloud-images.ubuntu.com instead, and
                use its name in the third command. Then close this form and open it again, and the template will be in the list.
              </p>
            </div>
          )}
        </>
      )}
      {input("name", "Name", "Also used as its hostname. Lowercase letters, digits and dashes, such as media-1.", {
        maxLength: 63,
      })}
      {input("id", "ID", "Proxmox suggests the next free ID.", number)}

      <h3>Size</h3>
      {input("cores", "CPU cores", node ? `This node has ${node.cpus}.` : undefined, number)}
      {input(
        "memory",
        "Memory (MB)",
        node ? `This node has ${node.maxMemoryMb} MB in total. 2048 MB is 2 GB.` : undefined,
        number,
      )}
      {input(
        "disk",
        "Disk size (GB)",
        vmTemplate ? `The template's disk is ${vmTemplate.diskGb} GB, so it can't be smaller than that.` : undefined,
        number,
      )}
      {select(
        "storage",
        "Disk storage",
        storage.length === 0 ? (
          <option value="">None on this node</option>
        ) : (
          storage.map((s) => (
            <option key={s.name} value={s.name}>
              {s.name} ({formatBytes(s.free)} free)
            </option>
          ))
        ),
      )}

      <h3>Network</h3>
      {select(
        "bridge",
        "Bridge",
        (node?.bridges ?? []).map((bridge) => <option key={bridge}>{bridge}</option>),
      )}
      {select(
        "network",
        "Address",
        <>
          <option value="dhcp">Automatic (DHCP)</option>
          <option value="fixed">Static</option>
        </>,
      )}
      {typed.network === "fixed" && (
        <>
          {input(
            "address",
            "IP address (CIDR)",
            "An unused address on the network selected above, such as 192.0.2.50/24. IBRAMENU must be able to reach it there to set the server up.",
          )}
          {input("gateway", "Gateway", "Usually your router's address, such as 192.0.2.1.")}
        </>
      )}
      {input("dns", "DNS server", "Leave empty to use the node's.", { required: false })}

      <h3>Signing in</h3>
      {typed.kind === "vm" && input("login", "Username", "For example your first name in lowercase. Not root.")}
      {input(
        "sshKey",
        "Your public SSH key",
        typed.kind === "vm"
          ? "One line that starts with ssh-ed25519 or ssh-rsa. No password is set, so this key is the only way to sign in: you won't be able to log in at the Proxmox console."
          : "One line that starts with ssh-ed25519 or ssh-rsa. Without a key or a console password, the only way in is from the node's shell, with pct enter and the ID.",
        { required: typed.kind === "vm" },
      )}
      <button type="button" className="quiet" aria-expanded={keyHelp} onClick={() => setKeyHelp(!keyHelp)}>
        Where do I get this key?
      </button>
      {keyHelp && (
        <div className="confirm">
          <p>
            The key belongs to the computer you will sign in <em>from</em>. That can be your own computer, or the
            Proxmox server itself if you work in its shell. Only ever share the public half, the file ending in .pub.
          </p>
          <p>
            <strong>On a Mac, on Linux, or in the shell of the Proxmox server</strong>, run this. It shows the key
            the computer has, whichever kind it is, and makes one first if there is none:
          </p>
          <pre className="wrap">{"ls ~/.ssh/id_*.pub >/dev/null 2>&1 || ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519; cat ~/.ssh/id_*.pub"}</pre>
          <p>
            <strong>On Windows</strong>, in PowerShell, show the key you have:
          </p>
          <pre className="wrap">type $env:USERPROFILE\.ssh\id_*.pub</pre>
          <p>If PowerShell says it can't find one, make a key and run the line above again:</p>
          <pre className="wrap">ssh-keygen -t ed25519</pre>
          <p>
            When a key is made, press Enter at each prompt, or type a passphrase to protect it. A key is one long line
            that starts with ssh-ed25519 or ssh-rsa. A Proxmox server usually has an ssh-rsa one, which works just as
            well. If several lines appear, the computer has several keys: copy any one of them.
          </p>
          <p>
            Paste that one line into the field above. Once the new server is running, sign in from that same computer with{" "}
            <code>ssh {typed.kind === "vm" ? typed.login.trim() || "your-name" : "root"}@its-address</code>.
          </p>
        </div>
      )}
      {input(
        "password",
        "Console password (optional)",
        typed.kind === "vm"
          ? "For the Proxmox console, when the network or your key isn't working. 12 to 64 characters. Use a unique one and keep it in a password manager. IBRAMENU passes it to Proxmox once and doesn't keep it."
          : "For root on the container's console in Proxmox, when the network or your key isn't working. 12 to 64 characters. Use a unique one and keep it in a password manager. IBRAMENU passes it to Proxmox once and doesn't keep it.",
        { required: false, type: "password", autoComplete: "new-password", minLength: 12, maxLength: 64 },
      )}
      <label>
        <input type="checkbox" checked={typed.onBoot} onChange={(event) => set({ onBoot: event.target.checked })} /> Start at boot
      </label>
      {typed.kind === "vm" && (
        <>
          <label>
            <input
              type="checkbox"
              checked={typed.guestAgent}
              aria-describedby={field("guestAgent-hint")}
              onChange={(event) => set({ guestAgent: event.target.checked })}
            />{" "}
            QEMU guest agent
          </label>
          <p className="muted" id={field("guestAgent-hint")}>
            {!typed.guestAgent
              ? "Proxmox won't ask the machine for its addresses, and shuts it down by pressing its power button."
              : typed.setup !== "none" && setupPort
                ? "Proxmox then shows the machine's addresses, shuts it down cleanly and pauses its disks for a backup. IBRAMENU turns the setting on and installs the agent during setup."
                : vmTemplate?.guestAgent
                  ? "Proxmox then shows the machine's addresses, shuts it down cleanly and pauses its disks for a backup. The template has the setting on already, so it should bring the agent."
                  : "IBRAMENU only turns the setting on. Install the package qemu-guest-agent on the machine yourself, or choose a setup below. Until the agent runs, Proxmox shows no addresses and waits a moment for it before each shutdown and backup."}
          </p>
        </>
      )}

      <h3>After it's created</h3>
      {setupPort ? (
        <>
          {select(
            "setup",
            "Set it up",
            <>
              <option value="manage">Install the agent and manage it here</option>
              <option value="read-only">Install the agent, read-only</option>
              <option value="none">Just create it</option>
            </>,
            typed.setup === "none"
              ? "You can still add it on the Linux servers page later."
              : "IBRAMENU signs in once over SSH, with a key generated for this run and destroyed afterwards. The server then appears under Linux servers.",
          )}
          {typed.setup !== "none" &&
            input(
              "server",
              "Address of this IBRAMENU",
              `As seen from the new server: a hostname or IP address. Its agent connects on port ${setupPort}.`,
            )}
          {typed.setup === "manage" && (
            <>
              <label>
                <input type="checkbox" checked={typed.docker} onChange={(event) => set({ docker: event.target.checked })} />{" "}
                Install Docker, ready for apps
              </label>
              {typed.docker && typed.kind === "container" && (
                <p className="muted">
                  Docker in a container is advanced: it needs a setting only root on the node can change, so the run pauses and shows you a command to run there. For most people a virtual machine suits Docker better.
                </p>
              )}
              {typed.docker && known && (
                <fieldset className="apps-choice">
                  <legend>Apps to install (optional)</legend>
                  <p className="muted">
                    Pick a bundle or single apps. They're installed with default settings once Docker is ready. Apps that need extra access or settings from you can be
                    added on the Apps page afterwards.
                  </p>
                  <AppPicker
                    name={field("app")}
                    catalogue={known.apps}
                    bundles={known.bundles}
                    chosen={typed.apps}
                    onChange={(apps) => set({ apps })}
                    blocked={(app) => whyNotInSet(app)}
                    folded
                  />
                  {(() => {
                    const chosen = known.apps.filter((app) => typed.apps.includes(app.id) && !whyNotInSet(app));
                    const needed = chosen.reduce((sum, app) => sum + (app.memoryMb ?? 0), 0);
                    if (chosen.length === 0) return null;
                    return (
                      <p className={needed > Number(typed.memory) ? "bad" : "muted"}>
                        {chosen.length === 1 ? "1 app chosen" : `${chosen.length} apps chosen`}
                        {needed > 0 ? `. Together they recommend about ${memoryWords(chosen)} of memory, and this server gets ${typed.memory} MB` : ""}.
                        {needed > Number(typed.memory) ? " Give it more memory above, or choose fewer apps." : ""}
                      </p>
                    );
                  })()}
                </fieldset>
              )}
            </>
          )}
        </>
      ) : (
        <p className="muted">
          IBRAMENU will only create it, because the agent port is turned off or there are no agent binaries to serve.
          You can add the new server on the Linux servers page afterwards.
        </p>
      )}
    </Form>
  );
}

const stepWords: Record<CreateStep["name"], string> = {
  create: "Create the container from its template",
  clone: "Clone the template into a new virtual machine",
  configure: "Set its size, network and login",
  resize: "Resize its disk",
  keyctl: "Allow Docker in the container",
  start: "Start it",
  address: "Find it on the network",
  agent: "Install the IBRAMENU agent",
  docker: "Install Docker",
  apps: "Install the apps",
  key: "Remove the temporary key",
  backup: "Check that it's backed up",
  stop: "Stop it",
  delete: "Delete it, with its disks",
};

const stepStates: Record<CreateStep["state"], string> = {
  waiting: "Not started",
  running: "In progress",
  ok: "Done",
  skipped: "Not needed",
  failed: "Failed",
  unknown: "Outcome unknown",
  asking: "Waiting for you",
  attention: "Needs attention",
  stopped: "Stopped by you",
};

const runStates: Record<CreateRun["state"], string> = {
  running: "In progress",
  failed: "Stopped at a failed step",
  paused: "Waiting for you",
  ok: "Created and running",
  kept: "Kept as is",
  removing: "Being removed",
  removed: "Removed",
};

/** One run, with every step and what can be done after a failure. */
function RunCard({ run, onChanged }: { run: CreateRun; onChanged: (run: CreateRun) => void }) {
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const can = useCan();
  const title = `${run.name} (${kindWord(run.kind)} ${run.guestId})`;
  const removal = run.steps.some((step) => step.name === "stop" || step.name === "delete");
  const made = run.steps.some((step) => (step.name === "create" || step.name === "clone") && step.state === "ok");
  const question = run.steps.find((step) => step.state === "asking");
  const stopped = run.state === "failed" || run.state === "paused";
  // The person stopped the run themselves: nothing failed.
  const byPerson = run.state === "failed" && run.steps.some((step) => step.state === "stopped");
  const [stopping, setStopping] = useState(false);

  async function keep() {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      onChanged(await keepCreateRun(run.id));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function retry() {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      onChanged(await retryCreateRun(run.id));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <li>
      <div className="row">
        <strong>{title}</strong>
        <span
          role={underWay(run) ? "status" : undefined}
          className={
            run.state === "ok"
              ? "good"
              : byPerson
                ? undefined
                : run.state === "failed"
                  ? "bad"
                : run.state === "removed" || run.state === "kept"
                  ? "muted"
                  : underWay(run)
                    ? "working"
                    : undefined
          }
        >
          {byPerson ? "Stopped by you" : (runStates[run.state] ?? run.state)}
        </span>
        {run.state === "running" && can.admin && !stopping && (
          <button type="button" className="quiet" aria-label={`Stop creating ${run.name}`} onClick={() => setStopping(true)}>
            Stop
          </button>
        )}
      </div>
      {run.state === "running" && stopping && (
        <Question
          title={`Stop creating ${run.name}?`}
          warning="IBRAMENU stops at the step it's on. What that step had begun is taken back where Proxmox can, and what was finished before stays. Afterwards you can go on, keep the guest as it is, or have it removed."
          yes="Yes, stop"
          cancel="Keep going"
          onYes={async () => {
            setProblem("");
            onChanged(await stopCreateRun(run.id));
            setStopping(false);
          }}
          onCancel={() => setStopping(false)}
        />
      )}
      <p className="muted">
        On {run.address.replace("https://", "")}, node {run.node} · {run.user}, {formatTime(run.startedAt)}
      </p>
      <ul className="jobs" aria-label={`Steps for ${run.name}`}>
        {run.steps.map((step) => (
          <li key={step.name}>
            <p>
              <strong>{stepWords[step.name] ?? step.name}</strong>
              {": "}
              <span
                className={
                  step.state === "ok"
                    ? "good"
                    : step.state === "failed" || step.state === "unknown" || step.state === "attention"
                      ? "bad"
                      : step.state === "running" || step.state === "asking" || step.state === "stopped"
                        ? undefined
                        : "muted"
                }
              >
                {stepStates[step.state] ?? step.state}
              </span>
            </p>
            {step.detail && step.state !== "asking" && <p className="wrap">{step.detail}</p>}
            {step.name === "apps" && run.appSet && <SetItems set={run.appSet} />}
          </li>
        ))}
      </ul>
      {run.state === "ok" && !run.setup && (
        <p>
          It's on the Proxmox page. To see its system and updates here, add it on the <PageLink to="/linux">Linux servers</PageLink> page.
        </p>
      )}
      {(run.state === "ok" || run.state === "kept") && run.consolePassword && (
        <div className="confirm">
          <p>
            <strong>About the console password.</strong> It is for emergencies, on the {run.kind === "vm" ? "machine" : "container"}'s console in Proxmox
            {run.kind === "vm" ? "" : ", where you sign in as root"}. Day to day, sign in with your SSH key.
          </p>
          <ul>
            <li>Keep it in a password manager, and do not use it anywhere else.</li>
            <li>
              Leave SSH as it is: the usual templates accept keys only. If yours also accepts passwords, turn that off
              with <code>PasswordAuthentication no</code> in /etc/ssh/sshd_config.
            </li>
            <li>
              To change it, sign in and run <code>passwd</code>.{" "}
              {run.kind === "vm" ? "Proxmox keeps a scrambled copy under Cloud-Init, which you can clear there. " : ""}
              IBRAMENU kept no copy.
            </li>
          </ul>
        </div>
      )}
      {run.state === "ok" && run.setup && (
        <>
          <p>
            The new server is ready{run.hostAddress ? ` at ${run.hostAddress}` : ""}. Its system, services and updates are
            under <PageLink to="/linux">Linux servers</PageLink>, and its power, snapshots and backups on the{" "}
            <PageLink to="/proxmox">Proxmox</PageLink> page.
          </p>
          {run.setup.docker && !run.setup.apps?.length && (
            <p>
              Docker is installed, so the server is ready for apps: <PageLink to="/apps">install one on the Apps page</PageLink>.
              Its containers show up with the server under Linux servers.
            </p>
          )}
          {run.setup.docker && Boolean(run.setup.apps?.length) && (
            <p>
              Docker is installed, and your apps are on the <PageLink to="/apps">Apps page</PageLink>, each with a link to open it. Open each new app now and set up its
              first account, before someone else on your network does.
            </p>
          )}
        </>
      )}
      {run.state === "kept" && (
        <p>
          The run ended early and the guest was left as is, on the Proxmox page. Steps marked Not needed were skipped.
        </p>
      )}
      {run.state === "paused" && question?.name === "address" && !asking && (
        <div className="confirm ask">
          <p>
            <strong>This step needs you.</strong> The machine got its address from DHCP, and Proxmox can't report it. Enter it here to continue.
          </p>
          <Form
            button={"Continue"}
            onSend={async (values) => onChanged(await addressCreateRun(run.id, String(values.get(`address-${run.id}`))))}
          >
            <Field
              name={`address-${run.id}`}
              label={`Address of ${run.name}`}
              hint="For example 192.0.2.50. Your router lists it with its DHCP clients, under the machine's name. The machine also prints it on its Proxmox console while it boots."
              inputMode="decimal"
              autoComplete="off"
              spellCheck={false}
            />
          </Form>
          <div className="row">
            <button type="button" aria-disabled={busy} aria-label={`Keep ${run.name} as is`} onClick={() => void keep()}>
              Keep it as is
            </button>
            <button type="button" className="danger" aria-label={`Remove ${run.name}`} onClick={() => setAsking(true)}>
              Remove what was created
            </button>
          </div>
        </div>
      )}
      {run.state === "paused" && question && question.name !== "address" && !asking && (
        <div className="confirm ask">
          <p>
            <strong>This step needs you.</strong> Docker in a container needs a setting only root on the node can change. Open the shell of node {run.node} in Proxmox and run:
          </p>
          <pre className="wrap">{question.detail}</pre>
          <p className="muted">
            It lets the container use the kernel keyring, which Docker needs there. The container hasn't been started yet.
          </p>
          <div className="row">
            <button type="button" className="main" aria-disabled={busy} aria-label={`Continue with ${run.name}`} onClick={() => void retry()}>
              I've run it, continue
            </button>
            <button type="button" aria-disabled={busy} aria-label={`Keep ${run.name} as is`} onClick={() => void keep()}>
              Keep it as is
            </button>
            <button type="button" className="danger" aria-label={`Remove ${run.name}`} onClick={() => setAsking(true)}>
              Remove what was created
            </button>
          </div>
        </div>
      )}
      {run.state === "failed" && !asking && (
        <div className="confirm">
          <p>
            {removal
              ? "Removal stopped at the step marked Failed. Nothing else was touched."
              : byPerson
                ? made
                  ? "Nothing was removed: the new guest exists in Proxmox, as far as the run got. Go on from the stopped step, keep the guest and finish it yourself, or have IBRAMENU remove it."
                  : "The run stopped before the guest was finished in Proxmox. You can go on from the stopped step."
                : made
                  ? "Nothing was removed: the new guest exists in Proxmox. Retry the failed step, keep the guest and finish it yourself, or have IBRAMENU remove it."
                  : "Nothing was created in Proxmox. You can try again, for example after fixing what the step reported."}
          </p>
          <div className="row">
            <button type="button" aria-disabled={busy} aria-label={`Try again for ${run.name}`} onClick={() => void retry()}>
              {removal ? "Retry removal" : byPerson ? "Go on from the stopped step" : "Retry the failed step"}
            </button>
            {!removal && made && (
              <button type="button" aria-disabled={busy} aria-label={`Keep ${run.name} as is`} onClick={() => void keep()}>
                Keep it as is
              </button>
            )}
            {!removal && made && (
              <button type="button" className="danger" aria-label={`Remove ${run.name}`} onClick={() => setAsking(true)}>
                Remove what was created
              </button>
            )}
          </div>
        </div>
      )}
      {run.state === "failed" && run.asksAddress && !removal && !asking && run.steps.some((s) => s.name === "agent" && s.state === "failed") && (
        <div className="confirm">
          <p>If the address{run.hostAddress ? ` ${run.hostAddress}` : ""} isn't the machine's, enter the right one to try again.</p>
          <Form
            button={"Try this address"}
            onSend={async (values) => onChanged(await addressCreateRun(run.id, String(values.get(`address-${run.id}`))))}
          >
            <Field
              name={`address-${run.id}`}
              label={`Address of ${run.name}`}
              hint="For example 192.0.2.50. Your router lists it with its DHCP clients, under the machine's name. The machine also prints it on its Proxmox console while it boots."
              inputMode="decimal"
              autoComplete="off"
              spellCheck={false}
            />
          </Form>
        </div>
      )}
      {asking && stopped && (
        <div className="confirm ask">
          <Form
            button="Yes, delete it"
            onSend={async (values) => {
              onChanged(
                await removeCreateRun(run.id, String(values.get(`confirm-${run.id}`)), String(values.get(`password-${run.id}`))),
              );
              setAsking(false);
            }}
            extra={
              <button type="button" onClick={() => setAsking(false)}>
                Keep it
              </button>
            }
          >
            <p>
              <strong>Delete {title}?</strong> It's stopped and deleted along with its disks. This can't be undone. IBRAMENU first checks it's the guest this run created.
            </p>
            <Field
              name={`confirm-${run.id}`}
              label={`Type ${run.name} to confirm`}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
            />
            <Field name={`password-${run.id}`} label="Your password" type="password" autoComplete="current-password" />
          </Form>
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
