import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  getCreateOptions,
  addressCreateRun,
  getCreateRuns,
  keepCreateRun,
  listProxmox,
  removeCreateRun,
  removeCreateToken,
  retryCreateRun,
  setCreateToken,
  startCreateRun,
  type Connection,
  type CreateNode,
  type CreateOptions,
  type CreateRun,
  type CreateSetup,
  type CreateStep,
  type GuestSpec,
} from "./api";
import { Field, Form } from "./Form";
import { formatBytes, formatTime } from "./format";
import { agentAddress } from "./LinuxPage";
import { PageLink } from "./PageLink";

const checkEvery = 2_000; // milliseconds, while a run is under way

const rights =
  "VM.Allocate VM.Clone VM.Config.CPU VM.Config.Memory VM.Config.Disk VM.Config.Network VM.Config.Options " +
  "VM.Config.Cloudinit VM.PowerMgmt VM.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use";

const underWay = (run: CreateRun) => run.state === "running" || run.state === "removing";
const kindWord = (kind: CreateRun["kind"]) => (kind === "vm" ? "virtual machine" : "container");

/** Creates new virtual machines and containers on connected Proxmox servers. */
export function CreatePage() {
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
        Make a new container or virtual machine on a Proxmox server. IBRAMENU takes one step at a time and shows each
        one. If a step fails it stops there, and nothing is removed unless you say so.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!connections && !problem && <p role="status">Loading…</p>}
      {connections && connected.length === 0 && (
        <p className="empty">
          {connections.length === 0
            ? "No Proxmox server is connected yet. Connect one on the Proxmox page first."
            : "No connected Proxmox server answers at the moment. The Proxmox page says why."}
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
            : "Creating is off: IBRAMENU cannot make new guests on this server."}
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
          <strong>This token can do more than IBRAMENU needs.</strong> A token with less is safer if it ever gets into
          the wrong hands. Beyond what creating needs, it has these rights:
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
        Creating a guest needs more rights in Proxmox than starting and stopping one, so it has a token of its own. You
        can leave it out: everything else in IBRAMENU works without it.
      </p>
      <p>
        <strong>What this token can do.</strong> Proxmox has one right, VM.Allocate, for both creating and deleting a
        guest. A token that can create can therefore also delete, on the paths you give it. IBRAMENU itself only ever
        deletes a guest that one of its own runs created, when you ask for that and confirm with your password.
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
          Run these commands on the Proxmox server, as root. They make a role with the rights for creating, and a user
          with a token that has that role. The last one shows the secret.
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
          <code>/vms</code> lets it create guests, and copy your templates. <code>/storage</code> lets it use space
          for their disks, and <code>/sdn/zones</code> lets it attach them to your networks. To limit it, use narrower
          paths, such as <code>/storage/local-lvm</code> for one storage or <code>/sdn/zones/localnetwork/vmbr0</code>{" "}
          for one network. If a right is missing, the step that needs it fails and names it.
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
  /** What to do on the server once it runs. */
  setup: "none" | CreateSetup["level"];
  docker: boolean;
  server: string;
}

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
          setup: setupPort ? "manage" : "none",
          docker: false,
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
  if (!options || !typed) return <p role="status">Asking Proxmox what a new server can be made from…</p>;
  if (options.nodes.length === 0) return <p className="empty">No node of this server is online.</p>;

  const node = options.nodes.find((n) => n.name === typed.node);
  const { templates, storage } = choices(node, typed.kind);
  const vmTemplate = typed.kind === "vm" ? node?.vmTemplates.find((t) => String(t.id) === typed.template) : undefined;

  const usable = templates.some((t) => t.usable);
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
        aria-describedby={hint ? field(`${name}-hint`) : undefined}
        onChange={(event) => {
          if (name === "kind") move(event.target.value as GuestSpec["kind"], typed.node);
          else if (name === "node") move(typed.kind, event.target.value);
          else set({ [name]: event.target.value });
        }}
      >
        {list}
      </select>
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
      value={String(typed[name])}
      onChange={(event) => set({ [name]: event.target.value })}
      autoComplete="off"
      autoCapitalize="none"
      spellCheck={false}
      {...more}
    />
  );
  const number = { inputMode: "numeric", pattern: "[0-9]+" };

  async function check() {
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
      password: typed!.kind === "vm" && typed!.password ? typed!.password : undefined,
      onBoot: typed!.onBoot,
    };
    if (!spec.template) {
      throw new Error(
        spec.kind === "vm"
          ? "This node has no template for virtual machines. Make one first: the steps are under \"How do I make a template?\"."
          : "This node has no container template. Download one in Proxmox first: open a storage, CT Templates, Templates.",
      );
    }
    if (!spec.storage) throw new Error("No storage on this node can hold the disk of this kind of guest.");
    if (!spec.bridge) throw new Error("This node has no network to attach the guest to.");
    let setup: CreateSetup | undefined;
    if (setupPort && typed!.setup !== "none") {
      const server = agentAddress(typed!.server, setupPort);
      if (!server) {
        throw new Error(
          "Enter the address of this IBRAMENU as the new server reaches it: a name or an IP address, such as 192.0.2.10.",
        );
      }
      setup = { level: typed!.setup, docker: typed!.setup === "manage" && typed!.docker, server };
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
            Change something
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
          {spec.address === "dhcp" ? "address given by your network" : `address ${spec.address}`}.{" "}
          {spec.onBoot ? "It starts with its node." : "It does not start with its node."}
        </p>
        <p>
          {spec.kind === "vm"
            ? `IBRAMENU copies the template, sets its size, network and sign-in, grows its disk and starts it. You sign in as ${spec.login} with your SSH key${spec.password ? ", or with the console password on its console in Proxmox" : ""}.`
            : `IBRAMENU makes the container from ${spec.template.split("/").pop()} and starts it. It is never a privileged container.` +
              (spec.sshKey
                ? " You sign in as root with your SSH key."
                : " It has no password and no key, so the only way in is the node's shell, with the command pct enter and its ID.")}
        </p>
        {setup ? (
          <>
            <p>
              Then IBRAMENU signs in to the new server once, with a key it makes for this run alone, and installs its
              agent{setup.level === "manage" ? " so that you can manage the server here" : " so that you can look at the server here"}
              {setup.docker ? ", and Docker with Compose from Docker's own package source" : ""}. The agent calls{" "}
              {setup.server}. At the end the key is removed from the server and destroyed, and IBRAMENU checks whether a
              backup job covers the new server.
            </p>
            {spec.kind === "vm" && spec.address === "dhcp" && (
              <p>
                <strong>You may be asked for the machine's address.</strong> Proxmox cannot tell IBRAMENU which address
                your network gave a virtual machine, unless the template has the QEMU guest agent. Without it, the run
                pauses after the start and asks you. Entering a fixed address under Network avoids that.
              </p>
            )}
            {setup.docker && spec.kind === "container" && (
              <p>
                <strong>Docker in a container needs one setting that only root on the node may change.</strong> The run
                pauses before the container starts and shows you the one command to run on the node.
              </p>
            )}
          </>
        ) : (
          <p>IBRAMENU only creates it. Nothing is installed on it.</p>
        )}
        <p className="muted">
          If a step fails, IBRAMENU stops and shows which one. What was made until then stays, until you decide.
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
        "Kind",
        <>
          <option value="container">Container (LXC)</option>
          <option value="vm">Virtual machine</option>
        </>,
        typed.kind === "vm"
          ? "A virtual machine is a whole computer of its own. It is the recommended home for Docker."
          : "A container shares the node's system, so it is light and starts fast. Docker in a container is possible, but it can break with updates: use a virtual machine for Docker unless you know why not.",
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
        typed.kind === "vm" ? "Template to copy" : "Template",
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
          ? "A template is a virtual machine that was prepared once and is copied from then on. It needs a Cloud-Init drive, which is how Proxmox gives the copy its name, address and key."
          : "Templates are downloaded in Proxmox: open a storage, CT Templates, Templates.",
      )}
      {typed.kind === "vm" && (
        <>
          <button type="button" className="quiet" aria-expanded={templateHelp || !usable} onClick={() => setTemplateHelp(!templateHelp)}>
            How do I make a template?
          </button>
          {(templateHelp || !usable) && (
            <div className="confirm">
              <p>
                {usable
                  ? "You make a template once, in Proxmox, and IBRAMENU copies it for every new virtual machine."
                  : "This node has no template that IBRAMENU can copy yet. You make one once, in Proxmox, and IBRAMENU copies it for every new virtual machine."}{" "}
                Open the shell of node {typed.node} in Proxmox and run these five commands. They download Debian 13 as
                its makers publish it for this purpose, and turn it into a template with a Cloud-Init drive.
              </p>
              <pre className="wrap">{templateCommands(typed.storage || "local-lvm", typed.bridge || "vmbr0")}</pre>
              <p>Three things may differ on your server:</p>
              <ul>
                <li>
                  <strong>9000</strong> is the template's ID, five times. Use any ID that is free. A high number keeps
                  templates apart from your servers.
                </li>
                <li>
                  <strong>{typed.storage || "local-lvm"}</strong> is the storage for its disk, twice. It is the one
                  chosen under "Storage for the disk" below, so choose another there to change it here.
                </li>
                <li>
                  <strong>{typed.bridge || "vmbr0"}</strong> is the network of the node, as chosen under Network below.
                </li>
              </ul>
              <p>
                For Ubuntu, download a file that ends in -cloudimg-amd64.img from cloud-images.ubuntu.com instead, and
                use its name in the third command. Then close this form and open it again: the template is in the
                list.
              </p>
            </div>
          )}
        </>
      )}
      {input("name", "Name", "Also its name on the network. Small letters, digits and dashes, such as media-1.", {
        maxLength: 63,
      })}
      {input("id", "ID", "Proxmox suggests the next free number.", number)}

      <h3>Size</h3>
      {input("cores", "Processor cores", node ? `This node has ${node.cpus}.` : undefined, number)}
      {input(
        "memory",
        "Memory in MB",
        node ? `This node has ${node.maxMemoryMb} MB in all. 2048 MB is 2 GB.` : undefined,
        number,
      )}
      {input(
        "disk",
        "Disk in GB",
        vmTemplate ? `The template's disk has ${vmTemplate.diskGb} GB, so not less than that.` : undefined,
        number,
      )}
      {select(
        "storage",
        "Storage for the disk",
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
        "Network of the node",
        (node?.bridges ?? []).map((bridge) => <option key={bridge}>{bridge}</option>),
      )}
      {select(
        "network",
        "Address",
        <>
          <option value="dhcp">Given by my network (DHCP)</option>
          <option value="fixed">I enter one</option>
        </>,
      )}
      {typed.network === "fixed" && (
        <>
          {input(
            "address",
            "Address with network size",
            "A free address on the network chosen above, such as 192.0.2.50/24. To set the server up, this IBRAMENU must be able to reach it there.",
          )}
          {input("gateway", "Gateway", "Usually the address of your router, such as 192.0.2.1.")}
        </>
      )}
      {input("dns", "DNS server", "Leave empty to use the one of the node.", { required: false })}

      <h3>Signing in</h3>
      {typed.kind === "vm" && input("login", "Name to sign in with", "For example your first name in small letters. Not root.")}
      {input(
        "sshKey",
        "Your public SSH key",
        typed.kind === "vm"
          ? "One line that starts with ssh-ed25519 or ssh-rsa. No password is set, so this key is the only way to sign in: the console in Proxmox will not let you in."
          : "One line that starts with ssh-ed25519 or ssh-rsa. No password is set. Without a key, the only way in is the node's shell, with the command pct enter and the ID.",
        { required: typed.kind === "vm" },
      )}
      <button type="button" className="quiet" aria-expanded={keyHelp} onClick={() => setKeyHelp(!keyHelp)}>
        Where do I get this key?
      </button>
      {keyHelp && (
        <div className="confirm">
          <p>
            The key belongs to the computer you will sign in <em>from</em>. That can be your own computer, or the
            Proxmox server itself if you work in its shell. Only ever give out the public half, the file that ends in
            .pub.
          </p>
          <p>
            <strong>On Windows</strong>, in PowerShell, show the key you have:
          </p>
          <pre className="wrap">type $env:USERPROFILE\.ssh\id_ed25519.pub</pre>
          <p>
            <strong>On a Mac, on Linux, or in the shell of the Proxmox server:</strong>
          </p>
          <pre className="wrap">cat ~/.ssh/id_ed25519.pub</pre>
          <p>
            If it says there is no such file, try id_rsa.pub in the same folder, which older setups and many Proxmox
            servers have. If there is neither, make a key, press Enter at each question, and show it again:
          </p>
          <pre className="wrap">ssh-keygen -t ed25519</pre>
          <p>
            Copy the whole line into the field above. When the new server runs, sign in from that same computer with{" "}
            <code>ssh {typed.kind === "vm" ? typed.login.trim() || "your-name" : "root"}@its-address</code>.
          </p>
        </div>
      )}
      {typed.kind === "vm" &&
        input(
          "password",
          "Console password (optional)",
          "A way in through the machine's console in Proxmox when the network or your key does not work. 12 to 64 characters. Use one that you use nowhere else and keep it in a password manager. IBRAMENU passes it to Proxmox once and does not keep it.",
          { required: false, type: "password", autoComplete: "new-password", minLength: 12, maxLength: 64 },
        )}
      <label>
        <input type="checkbox" checked={typed.onBoot} onChange={(event) => set({ onBoot: event.target.checked })} /> Start
        it when its node starts
      </label>

      <h3>After it is created</h3>
      {setupPort ? (
        <>
          {select(
            "setup",
            "Set it up",
            <>
              <option value="manage">Install the agent, to manage it here</option>
              <option value="read-only">Install the agent, to look only</option>
              <option value="none">Only create it</option>
            </>,
            typed.setup === "none"
              ? "You can still add it on the Linux servers page later."
              : "IBRAMENU signs in to the new server once over SSH, with a key that it makes for this run and destroys afterwards. It then appears under Linux servers.",
          )}
          {typed.setup !== "none" &&
            input(
              "server",
              "Address of this IBRAMENU",
              `As the new server reaches it: a name or an IP address. Its agent calls it on port ${setupPort}.`,
            )}
          {typed.setup === "manage" && (
            <>
              <label>
                <input type="checkbox" checked={typed.docker} onChange={(event) => set({ docker: event.target.checked })} />{" "}
                Install Docker, ready for apps
              </label>
              {typed.docker && typed.kind === "container" && (
                <p className="muted">
                  Docker in a container is the advanced way. It needs a setting that only root on the node may change, so
                  the run pauses and shows you one command to run there. For most people a virtual machine is the better
                  home for Docker.
                </p>
              )}
            </>
          )}
        </>
      ) : (
        <p className="muted">
          IBRAMENU only creates it, because its port for agents is turned off or it has no agent programs to hand out.
          You can add the new server on the Linux servers page afterwards.
        </p>
      )}
    </Form>
  );
}

const stepWords: Record<CreateStep["name"], string> = {
  create: "Create the container from its template",
  clone: "Copy the template into a new virtual machine",
  configure: "Set its size, network and sign-in",
  resize: "Grow its disk",
  keyctl: "Allow Docker in the container",
  start: "Start it",
  address: "Find it on the network",
  agent: "Install the IBRAMENU agent",
  docker: "Install Docker",
  key: "Remove the temporary key",
  backup: "Check that it is backed up",
  stop: "Stop it",
  delete: "Delete it, with its disks",
};

const stepStates: Record<CreateStep["state"], string> = {
  waiting: "Not started",
  running: "Under way",
  ok: "Done",
  skipped: "Not needed",
  failed: "Failed",
  unknown: "Outcome unknown",
  asking: "Waiting for you",
  attention: "Look at this",
};

const runStates: Record<CreateRun["state"], string> = {
  running: "Under way",
  failed: "Stopped at a failed step",
  paused: "Waiting for you",
  ok: "Created and running",
  kept: "Kept as it is",
  removing: "Being removed",
  removed: "Removed again",
};

/** One run, with every step and what can be done after a failure. */
function RunCard({ run, onChanged }: { run: CreateRun; onChanged: (run: CreateRun) => void }) {
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const title = `${run.name} (${kindWord(run.kind)} ${run.guestId})`;
  const removal = run.steps.some((step) => step.name === "stop" || step.name === "delete");
  const made = run.steps.some((step) => (step.name === "create" || step.name === "clone") && step.state === "ok");
  const question = run.steps.find((step) => step.state === "asking");
  const stopped = run.state === "failed" || run.state === "paused";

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
              : run.state === "failed"
                ? "bad"
                : run.state === "removed" || run.state === "kept"
                  ? "muted"
                  : undefined
          }
        >
          {runStates[run.state] ?? run.state}
        </span>
      </div>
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
                      : step.state === "running" || step.state === "asking"
                        ? undefined
                        : "muted"
                }
              >
                {stepStates[step.state] ?? step.state}
              </span>
            </p>
            {step.detail && step.state !== "asking" && <p className="wrap">{step.detail}</p>}
          </li>
        ))}
      </ul>
      {run.state === "ok" && !run.setup && (
        <p>
          It is listed on the Proxmox page, where you can stop it, take snapshots and back it up. To see its system
          and its updates here, add it on the <PageLink to="/linux">Linux servers</PageLink> page.
        </p>
      )}
      {(run.state === "ok" || run.state === "kept") && run.consolePassword && (
        <div className="confirm">
          <p>
            <strong>About the console password.</strong> It is for emergencies, on the machine's console in Proxmox.
            Day to day, sign in with your SSH key.
          </p>
          <ul>
            <li>Keep it in a password manager, and do not use it anywhere else.</li>
            <li>
              Leave SSH as it is: the usual templates accept keys only. If yours also accepts passwords, turn that off
              with <code>PasswordAuthentication no</code> in /etc/ssh/sshd_config.
            </li>
            <li>
              To change it, sign in and run <code>passwd</code>. Proxmox keeps a scrambled copy under Cloud-Init, which
              you can clear there. IBRAMENU kept no copy.
            </li>
          </ul>
        </div>
      )}
      {run.state === "ok" && run.setup && (
        <>
          <p>
            The new server is ready{run.hostAddress ? ` at ${run.hostAddress}` : ""}. Its system, services and updates are
            under <PageLink to="/linux">Linux servers</PageLink>, and its power, snapshots and backups on the{" "}
            <PageLink to="/">Proxmox</PageLink> page.
          </p>
          {run.setup.docker && (
            <p>
              Docker is installed, so the server is ready for apps: <PageLink to="/apps">install one on the Apps page</PageLink>.
              Its containers are shown with the server under Linux servers.
            </p>
          )}
        </>
      )}
      {run.state === "kept" && (
        <p>
          The run ended early and the guest stays as it is. It is listed on the Proxmox page. Steps marked Not needed
          were not taken.
        </p>
      )}
      {run.state === "paused" && question?.name === "address" && !asking && (
        <div className="confirm ask">
          <p>
            <strong>One step is yours.</strong> The machine is running and got its address from your network. Proxmox
            cannot tell IBRAMENU which one, so enter it here and the run goes on.
          </p>
          <Form
            button={"Go on"}
            onSend={async (values) => onChanged(await addressCreateRun(run.id, String(values.get(`address-${run.id}`))))}
          >
            <Field
              name={`address-${run.id}`}
              label={`Address of ${run.name}`}
              hint="For example 192.0.2.50. Your router lists it among the devices it gave an address to, under the machine's name. The machine also prints it on its console in Proxmox while it starts."
              inputMode="decimal"
              autoComplete="off"
              spellCheck={false}
            />
          </Form>
          <div className="row">
            <button type="button" aria-disabled={busy} aria-label={`Keep ${run.name} as it is`} onClick={() => void keep()}>
              Keep it as it is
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
            <strong>One step is yours.</strong> Docker in a container needs a setting that Proxmox lets only root on
            the node change. Open the shell of node {run.node} in Proxmox and run:
          </p>
          <pre className="wrap">{question.detail}</pre>
          <p className="muted">
            It lets the container use the kernel's key store, which Docker needs there. The container has not been
            started yet.
          </p>
          <div className="row">
            <button type="button" className="main" aria-disabled={busy} aria-label={`Go on with ${run.name}`} onClick={() => void retry()}>
              I have run it, go on
            </button>
            <button type="button" aria-disabled={busy} aria-label={`Keep ${run.name} as it is`} onClick={() => void keep()}>
              Keep it as it is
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
              ? "Removing stopped at the step marked Failed. Nothing else was touched."
              : made
                ? "The steps marked Done stay as they are: the new guest exists in Proxmox, and nothing was removed. You can try the failed step again, keep the guest as it is and finish it yourself, or have IBRAMENU remove it."
                : "Nothing was made in Proxmox. You can try again, for example after changing what the step complains about."}
          </p>
          <div className="row">
            <button type="button" aria-disabled={busy} aria-label={`Try again for ${run.name}`} onClick={() => void retry()}>
              {removal ? "Try removing again" : "Try the failed step again"}
            </button>
            {!removal && made && (
              <button type="button" aria-disabled={busy} aria-label={`Keep ${run.name} as it is`} onClick={() => void keep()}>
                Keep it as it is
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
          <p>If the address{run.hostAddress ? ` ${run.hostAddress}` : ""} was not the machine's, enter the right one to try again there.</p>
          <Form
            button={"Try at this address"}
            onSend={async (values) => onChanged(await addressCreateRun(run.id, String(values.get(`address-${run.id}`))))}
          >
            <Field
              name={`address-${run.id}`}
              label={`Address of ${run.name}`}
              hint="For example 192.0.2.50. Your router lists it among the devices it gave an address to, under the machine's name. The machine also prints it on its console in Proxmox while it starts."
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
              <strong>Delete {title}?</strong> IBRAMENU stops it if it runs, and deletes it with its disks. That cannot
              be undone. It only deletes the guest that this run created, and checks that first.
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
