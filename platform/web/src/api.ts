import type { Role } from "./Role";

/** The account that everyone signs in with when this IBRAMENU is a demo. */
export interface DemoAccount {
  name: string;
  password: string;
  /** Set in a visitor's own demo of a public demo: when it resets, in milliseconds since 1970. */
  ends?: number;
}

export type Session = (
  | { state: "setup" }
  | { state: "signed-out" }
  | {
      state: "signed-in";
      name: string;
      version: string;
      role: Role;
      /** Left out once the person is done with the tour and the list on the home page. */
      tour?: "new" | "guide";
      /** A newer version of IBRAMENU that has been released. Only administrators are told. */
      update?: { version: string; url: string };
      /** After how many minutes without the person doing anything they are signed out. Left out when that is off. */
      signOutAfter?: number;
    }
) & {
  /** Set when this IBRAMENU runs as a demo: its servers are made up. */
  demo?: DemoAccount;
};

/** A problem that the server explains in words meant for the person. */
export class Problem extends Error {}

/**
 * The window hears this when the server says that nobody is signed in any
 * more: the session ran out, or it was ended from somewhere else.
 */
export const signedOutEvent = "ibramenu:signed-out";

/**
 * When the person last clicked, typed, scrolled or moved the pointer, and
 * whether the server has been told since. The pages ask the server by
 * themselves every few seconds, so a request alone doesn't show that anyone
 * is there. The server signs out someone who did nothing for the time in
 * IBRAMENU_SIGN_OUT_AFTER_MINUTES, and goes by this mark. Opening the page counts.
 */
let lastInput = Date.now();
let unreported = true;
let lastReport = 0;
/** What a person does on a page. */
export const inputEvents = ["pointerdown", "pointermove", "keydown", "wheel", "touchstart"];
if (typeof window !== "undefined") {
  const touched = () => {
    lastInput = Date.now();
    unreported = true;
  };
  for (const event of inputEvents) window.addEventListener(event, touched, { capture: true, passive: true });
}

/** True if the person did something that the server has not heard of yet. */
export const hasNews = () => unreported;

/** How long ago the server was last told that the person is there, in seconds. */
export const toldSecondsAgo = () => (Date.now() - lastReport) / 1000;

/** How long ago the person last did something, in minutes. */
export const quietMinutes = () => (Date.now() - lastInput) / 60_000;

async function send<T>(method: string, path: string, body?: object, signal?: AbortSignal): Promise<T> {
  let response: Response;
  let answer: unknown;
  const headers: Record<string, string> = body ? { "Content-Type": "application/json" } : {};
  if (unreported) {
    headers["X-Ibramenu-Active"] = "1";
    unreported = false;
    lastReport = Date.now();
  }
  try {
    response = await fetch(`/api/v1${path}`, {
      method,
      signal,
      headers,
      body: body && JSON.stringify(body),
    });
    answer = await response.json();
  } catch {
    throw new Problem("Can't reach the IBRAMENU server. Check that it's running, then try again.");
  }
  if (!response.ok) {
    // Signing in itself answers 401 for a wrong password: that is not a session that ended.
    if (response.status === 401 && path !== "/session") window.dispatchEvent(new Event(signedOutEvent));
    const { error } = answer as { error?: string };
    throw new Problem(error ?? `The server returned an error (HTTP ${response.status}).`);
  }
  return answer as T;
}

export const getSession = (signal?: AbortSignal) => send<Session>("GET", "/session", undefined, signal);

export const setUp = (code: string, name: string, password: string) =>
  send<Session>("POST", "/setup", { code, name, password });

/**
 * Signs in. "code-needed" means that the password was right and the person
 * uses two-factor codes: ask for the code, and send all three again.
 */
export const signIn = (name: string, password: string, code?: string) =>
  send<Session | { state: "code-needed" }>("POST", "/session", { name, password, code });

export const signOut = () => send<Session>("DELETE", "/session");

/** Sets a new password. Every other session of the person ends. */
export const changePassword = (current: string, next: string) =>
  send<object>("POST", "/account/password", { current, new: next });

/** What a person can see about their own sign-in. */
export interface Account {
  twoFactor: boolean;
  /** How many recovery codes have not been used. */
  recoveryCodesLeft: number;
}

export const getAccount = (signal?: AbortSignal) => send<Account>("GET", "/account", undefined, signal);

/** What the authenticator app needs. uri is what the QR code says. */
export interface TwoFactorSetup {
  secret: string;
  uri: string;
}

/** Makes a secret for the authenticator app. Nothing is on until a code from the app is entered. */
export const startTwoFactor = (password: string) =>
  send<TwoFactorSetup>("POST", "/account/two-factor/setup", { password });

/** Turns two-factor codes on. The recovery codes in the answer are never shown again. */
export const turnOnTwoFactor = async (code: string) =>
  (await send<{ recoveryCodes: string[] }>("POST", "/account/two-factor", { code })).recoveryCodes;

export const turnOffTwoFactor = (password: string, code: string) =>
  send<object>("POST", "/account/two-factor/off", { password, code });

/** Replaces all recovery codes. */
export const newRecoveryCodes = async (password: string, code: string) =>
  (await send<{ recoveryCodes: string[] }>("POST", "/account/recovery-codes", { password, code })).recoveryCodes;

/** An account, as an administrator sees it. */
export interface Person {
  id: number;
  name: string;
  role: Role;
  twoFactor: boolean;
  /** When the account was added, in seconds. */
  createdAt: number;
}

export const listPeople = async (signal?: AbortSignal) =>
  (await send<{ people: Person[] }>("GET", "/people", undefined, signal)).people;

/** Each change to the accounts needs the administrator's own password again. */
// Each change to the accounts takes the administrator's own password, and
// their two-factor code if they use them. A code is only sent when there is one.
const proof = (password: string, code: string) => (code ? { password, code } : { password });

export const addPerson = (name: string, role: Role, newPassword: string, password: string, code = "") =>
  send<Person>("POST", "/people", { name, role, newPassword, ...proof(password, code) });

export const setPersonRole = (id: number, role: Role, password: string, code = "") =>
  send<Person>("PUT", `/people/${id}/role`, { role, ...proof(password, code) });

/** Sets a new password for someone else, turns their two-factor codes off and signs them out. */
export const resetPerson = (id: number, newPassword: string, password: string, code = "") =>
  send<object>("POST", `/people/${id}/password`, { newPassword, ...proof(password, code) });

export const removePerson = (id: number, password: string, code = "") =>
  send<object>("POST", `/people/${id}/remove`, proof(password, code));

/** A Proxmox server that IBRAMENU can read. */
export interface Connection {
  id: number;
  address: string;
  tokenId: string;
  /** The second token, which may start and stop guests. Without it, IBRAMENU only reads. */
  actionTokenId?: string;
  /** The third token, which may create guests. */
  createTokenId?: string;
  /** The certificate that was confirmed by hand, if any. */
  fingerprint?: string;
  /** Filled in when the server answers. Otherwise, problem says why not. */
  version?: string;
  problem?: string;
  /** The server shows another certificate than the one that was confirmed. An administrator can confirm the new one. */
  certChanged?: boolean;
}

/** The certificate that a connected server shows now. */
export interface SeenCertificate {
  /** Its SHA-256 fingerprint, as Proxmox shows it. */
  fingerprint: string;
  /** The system trusts it, so there is nothing to compare. */
  trusted: boolean;
  changed: boolean;
  /** The fingerprint that was confirmed before, if any. */
  was?: string;
}

export const getProxmoxCertificate = (id: number, signal?: AbortSignal) =>
  send<SeenCertificate>("GET", `/proxmox/${id}/certificate`, undefined, signal);

/** Accepts the certificate with this fingerprint for a connected server. Needs the password again. */
export const confirmProxmoxCertificate = (id: number, fingerprint: string, password: string) =>
  send<Connection>("POST", `/proxmox/${id}/certificate`, { fingerprint, password });

export interface ProxmoxRequest {
  address: string;
  /** Either a token that was made by hand, */
  tokenId?: string;
  secret?: string;
  /** or the setup code that IBRAMENU's command printed on the Proxmox server. */
  code?: string;
  fingerprint?: string;
  allowChanges?: boolean;
}

/** Either the server is connected, or the person has to confirm something first. */
export type ProxmoxAnswer =
  | { state: "connected"; connection: Connection; levels?: LevelResult[] }
  | { state: "confirm-certificate"; fingerprint: string }
  | { state: "confirm-rights"; rights: string[] };

export const listProxmox = async (signal?: AbortSignal) =>
  (await send<{ connections: Connection[] }>("GET", "/proxmox", undefined, signal)).connections;

export const addProxmox = (request: ProxmoxRequest) => send<ProxmoxAnswer>("POST", "/proxmox", request);

/** What a person lets IBRAMENU do on a Proxmox server, for the setup command. */
export interface SetupChoice {
  look?: boolean;
  control?: boolean;
  create?: boolean;
  /** With create: also let it download container templates. */
  templates?: boolean;
  /** Control only these guests. Left out, it is every guest. */
  guests?: number[];
  /** Use only these storages. Left out, it is every storage. */
  storages?: string[];
}

/** Makes the command that sets up IBRAMENU's accounts on a Proxmox server. Nothing is sent to that server. */
export const proxmoxSetupCommand = async (choice: SetupChoice) =>
  (await send<{ command: string }>("POST", "/proxmox/setup-command", choice)).command;

/** How one token of a setup code went: saved, or why not. */
export interface LevelResult {
  level: "look" | "control" | "create";
  tokenId?: string;
  problem?: string;
}

/** Saves the tokens of a setup code for a server that is already connected. */
export const saveSetupCode = (id: number, code: string) =>
  send<{ connection: Connection; levels: LevelResult[] }>("PUT", `/proxmox/${id}/setup-code`, { code });

export const removeProxmox = (id: number) => send<object>("DELETE", `/proxmox/${id}`);

export interface Node {
  name: string;
  online: boolean;
  /** The part of the processors in use, from 0 to 1. */
  cpu: number;
  cpus: number;
  /** Bytes. */
  memory: number;
  maxMemory: number;
  /** Seconds. */
  uptime: number;
}

export interface Guest {
  id: number;
  name: string;
  kind: "vm" | "container";
  node: string;
  /** What Proxmox calls it, such as "running" or "stopped". */
  status: string;
  template: boolean;
  cpu: number;
  cpus: number;
  memory: number;
  maxMemory: number;
  uptime: number;
  /** The tags the guest has in Proxmox, sorted. Left out when it has none. */
  tags?: string[];
  /** True if no backup job that is turned on covers the guest. */
  noBackup: boolean;
  /** True as well if a job covers it, but every such job is turned off. */
  backupOff?: boolean;
  /** The Linux server that this guest is, if its agent was added. */
  hostId?: number;
  hostName?: string;
  /** True if IBRAMENU itself appears to run in this guest. A best guess, for warnings. */
  self?: boolean;
}

export interface BackupJob {
  id: string;
  enabled: boolean;
  schedule: string;
  storage: string;
  /** Which guests it backs up, in words. */
  covers: string;
  /** Unix time, or 0 if Proxmox does not say. */
  nextRun: number;
}

export interface Storage {
  name: string;
  /** Empty for storage that all nodes share. */
  node: string;
  kind: string;
  active: boolean;
  /** True if the storage is allowed to hold backups. */
  backups?: boolean;
  used: number;
  total: number;
}

export interface Inventory {
  nodes: Node[];
  guests: Guest[];
  storage: Storage[];
  backupJobs: BackupJob[];
  /** Why the backup jobs could not be read. Then noBackup says nothing. */
  backupProblem?: string;
}

export const getInventory = (id: number, signal?: AbortSignal) =>
  send<Inventory>("GET", `/proxmox/${id}/inventory`, undefined, signal);

/** Either the action token is saved, or the person has to confirm its rights first. */
export type ActionTokenAnswer =
  | { state: "saved"; connection: Connection }
  | { state: "confirm-rights"; rights: string[] };

export const setActionToken = (id: number, tokenId: string, secret: string, allowMore?: boolean) =>
  send<ActionTokenAnswer>("PUT", `/proxmox/${id}/action-token`, { tokenId, secret, allowMore });

export const removeActionToken = (id: number) => send<object>("DELETE", `/proxmox/${id}/action-token`);

export type Action =
  | "start"
  | "shutdown"
  | "reboot"
  | "stop"
  | "snapshot"
  | "rollback"
  | "delete-snapshot"
  | "backup"
  | "restore"
  | "resize"
  | "download-template";

/** What goes with an action about a snapshot. The risky ones need the guest's name and the password. */
export interface ActionDetails {
  snapshot?: string;
  description?: string;
  confirm?: string;
  password?: string;
  /** Where a backup goes, and whether the guest keeps running ("snapshot") or is stopped meanwhile ("stop"). */
  storage?: string;
  mode?: "snapshot" | "stop";
}

/** A backup of a guest on a storage. */
export interface Backup {
  storage: string;
  /** How Proxmox names the backup. Empty if it can't be restored from here. */
  volume: string;
  /** Unix time. */
  time: number;
  /** Bytes. */
  size: number;
  notes: string;
  /** Protected backups are kept when older ones are cleared away. */
  protected: boolean;
}

export const getBackups = async (id: number, guest: number, signal?: AbortSignal) =>
  (await send<{ backups: Backup[] }>("GET", `/proxmox/${id}/guests/${guest}/backups`, undefined, signal)).backups;

/**
 * Restores a backup of a guest as a new guest with the ID newId, with its
 * disks on storage. The guest that was backed up isn't changed.
 */
export const restoreBackup = (id: number, guest: number, volume: string, newId: number, storage: string) =>
  send<Job>("POST", `/proxmox/${id}/guests/${guest}/restore`, { volume, newId, storage });

/** A saved state of a guest that it can be rolled back to. */
export interface Snapshot {
  name: string;
  description: string;
  /** Unix time. */
  time: number;
  /** True if it holds the memory of a running virtual machine. */
  memory: boolean;
}

/** A guest's snapshots. `unavailable` says why Proxmox can't take one of this guest, when it can't. */
export const getSnapshots = (id: number, guest: number, signal?: AbortSignal) =>
  send<{ snapshots: Snapshot[]; unavailable?: string }>("GET", `/proxmox/${id}/guests/${guest}/snapshots`, undefined, signal);

/** How large a guest is, and how large its node lets it be. */
export interface GuestSize {
  kind: "vm" | "container";
  running: boolean;
  cores: number;
  memoryMb: number;
  /** The disk the guest starts from, such as scsi0 or rootfs. Empty if IBRAMENU couldn't tell. */
  disk: string;
  diskStorage: string;
  diskGb: number;
  /** More than 1 for a virtual machine whose processor is changed in Proxmox. */
  sockets: number;
  maxCores: number;
  maxMemoryMb: number;
  /** What Proxmox holds back until the virtual machine is restarted. */
  pendingCores?: number;
  pendingMemoryMb?: number;
  /** What to type before the disk grows: the guest's name. */
  confirm: string;
}

export const getGuestSize = (id: number, guest: number, signal?: AbortSignal) =>
  send<GuestSize>("GET", `/proxmox/${id}/guests/${guest}/size`, undefined, signal);

/** Changes the processor, memory or disk of a guest. A larger disk needs the guest's name and the password. */
export const resizeGuest = (
  id: number,
  guest: number,
  order: { cores?: number; memoryMb?: number; diskGb?: number; confirm?: string; password?: string },
) => send<Job>("POST", `/proxmox/${id}/guests/${guest}/size`, order);

/** An action that IBRAMENU asked a Proxmox server for. */
export interface Job {
  id: number;
  /** The server, which stays known when its connection is removed. */
  address?: string;
  user: string;
  action: Action;
  /** The snapshot, the storage of a backup, or the ID of a restored guest, if the action is about one. */
  subject?: string;
  guestId: number;
  guestName: string;
  /** The connection it belongs to. */
  connectionId?: number;
  /** "unknown" means that IBRAMENU could not find out how it ended. "stopped" means that somebody stopped it from IBRAMENU. */
  state: "running" | "ok" | "failed" | "unknown" | "stopped";
  detail?: string;
  /** Unix time. */
  startedAt: number;
  /** Unix time. 0 while it runs. */
  finishedAt?: number;
}

/** The actions that can be stopped while they run: the ones that can take long. */
export const stoppable = (job: Job) =>
  job.state === "running" && (job.action === "backup" || job.action === "restore" || job.action === "download-template");

/** Asks Proxmox to stop a running backup, restore or template download. The job ends as "stopped" a moment later. */
export const stopProxmoxJob = (id: number, job: number) => send<Job>("POST", `/proxmox/${id}/jobs/${job}/stop`);

/** A line of the audit log: who did what, to which system, and the result. */
export interface AuditEntry {
  id: number;
  /** Unix time. */
  at: number;
  user: string;
  action: string;
  target: string;
  result: string;
}

/** Actions on all servers, newest first. before is the ID of the oldest one already shown. */
export const getJobHistory = (before?: number, signal?: AbortSignal) =>
  send<{ jobs: Job[]; more: boolean; hostJobs?: HostJob[]; moreHostJobs?: boolean }>(
    "GET",
    `/activity/jobs${before ? `?before=${before}` : ""}`,
    undefined,
    signal,
  );

/** Changes on all Linux servers and their Docker containers, newest first, older than the one with this ID. */
export const getHostJobHistory = (before: number) => send<{ jobs: HostJob[]; more: boolean }>("GET", `/activity/host-jobs?before=${before}`);

export const getAuditLog = (before?: number, signal?: AbortSignal) =>
  send<{ entries: AuditEntry[]; more: boolean }>("GET", `/activity/audit${before ? `?before=${before}` : ""}`, undefined, signal);

export const actOnGuest = (id: number, guest: number, action: Action, details?: ActionDetails) =>
  send<Job>("POST", `/proxmox/${id}/guests/${guest}/actions`, { action, ...details });

export const getJobs = async (id: number, signal?: AbortSignal) =>
  (await send<{ jobs: Job[] }>("GET", `/proxmox/${id}/jobs`, undefined, signal)).jobs;

/** How much a Linux server allows in one area. Only root on that server can change it. */
export type Level = "off" | "read-only" | "manage";

export interface Limits {
  system: Level;
  services: Level;
  docker: Level;
}

/** What the agent last read about a Linux server's system. */
export interface SystemFacts {
  hostname: string;
  /** The name for people, such as "Debian GNU/Linux 12 (bookworm)". */
  os: string;
  kernel: string;
  arch: string;
  /** Such as "kvm" or "lxc". Empty on a physical machine. */
  virtualization: string;
  uptimeSeconds: number;
  cpus: number;
  load1: number;
  /** Bytes. */
  memoryTotal: number;
  memoryUsed: number;
  /** Bytes, of the root file system. */
  diskTotal: number;
  diskUsed: number;
  /** The server's own file systems, "/" first. Older agents report none. */
  disks?: { mount: string; type: string; total: number; used: number; files?: number; filesUsed?: number }[];
  rebootRequired: boolean;
}

/** A Linux server that runs the IBRAMENU agent. */
export interface Host {
  id: number;
  name: string;
  /** True while the agent keeps calling. */
  connected: boolean;
  /** Unix time, or 0 if the agent never called. */
  lastSeen: number;
  agentVersion?: string;
  /** How the agent's last update of itself went, if it was undone. */
  agentNote?: string;
  /** Set when this IBRAMENU hands out a newer signed agent than the server runs. */
  agentUpdate?: AgentUpdate;
  limits?: Limits;
  facts?: SystemFacts;
  /** Why the facts could not be read. */
  problem?: string;
  /** Why the server's policy file can't be used, in the agent's words. Its limits are then all "off". */
  policyProblem?: string;
  /** True while two running machines call with this server's key, such as a guest and its clone. No change is sent then. */
  twoMachines?: boolean;
  /** The Proxmox guest that this server is, if a connected Proxmox server has it. */
  guest?: GuestRef;
  /**
   * Set when the server has a network hardware address of a guest it isn't linked to. Until an
   * administrator answers, nothing is done to a guest on this server's behalf.
   */
  guestQuestion?: GuestQuestion;
  /** True if IBRAMENU itself appears to run on this server. */
  self?: boolean;
}

/** Asks whether a Linux server is one of the guests that it has a hardware address of. */
export interface GuestQuestion {
  /** The guest it was linked to until now, if any. Only its number and name are set. */
  was?: GuestRef;
  /** server: the other Linux server that is linked to that guest now. */
  candidates: (GuestRef & { server?: string })[];
}

/** An administrator's answer to a GuestQuestion. */
export const answerGuestLink = (host: number, guest: GuestRef, answer: "yes" | "no") =>
  send<object>("POST", `/hosts/${host}/guest-link`, { connectionId: guest.connectionId, guest: guest.id, answer });

/** Drops what is saved about a server's guest, so that IBRAMENU looks again as for a new server. */
export const forgetGuestLink = (host: number) => send<object>("DELETE", `/hosts/${host}/guest-link`);

/** A guest of a Proxmox server, as far as a Linux server needs to name it. */
export interface GuestRef {
  connectionId: number;
  node: string;
  id: number;
  kind: "vm" | "container";
  name: string;
  /** What Proxmox calls its state, such as "running" or "stopped", a few seconds ago at most. */
  status?: string;
  /** True if its Proxmox server has an action token, so that it can be started, shut down and rebooted. */
  canAct?: boolean;
}

/** Where agents call. Needed for the command that adds a server. */
export interface AgentPort {
  port: string;
  /** The fingerprint of the key that agents recognise this IBRAMENU by. */
  pin: string;
  /** The kinds of processor that an agent program is at hand for. */
  architectures: string[];
  /** The signed version of the agent that is at hand, by kind of processor. */
  releases?: Record<string, string>;
}

/** One server's turn in a patch run. */
export interface PatchStep {
  hostId: number;
  hostName: string;
  /** How many packages were approved for it. */
  packages: number;
  state: "waiting" | "installing" | "checking" | "ok" | "failed" | "skipped";
  detail?: string;
  rebootRequired?: boolean;
  finishedAt?: number;
}

/** Installs approved updates on several servers in a row, and stops at the first that fails a check. */
export interface PatchRun {
  id: number;
  user: string;
  /** "stopping": a person asked to stop after the server that is being patched. */
  state: "running" | "stopping" | "ok" | "failed" | "stopped";
  detail?: string;
  startedAt: number;
  finishedAt?: number;
  steps: PatchStep[];
}

/**
 * A newer agent for a server, and how the server gets it: "button" from here, "policy" when the
 * server's system access isn't set to manage, "by-hand" for an agent built from the code.
 */
export interface AgentUpdate {
  version: string;
  way: "button" | "policy" | "by-hand";
}

/** One server in an update of several agents. "skipped" means the run ended before its turn. */
export interface AgentStep {
  hostId: number;
  hostName: string;
  from: string;
  to: string;
  state: "waiting" | "updating" | "ok" | "failed" | "skipped";
  detail?: string;
}

/** An update of several agents, one server at a time. It stops at the first that fails. */
export interface AgentRun {
  user: string;
  state: "running" | "stopping" | "ok" | "failed" | "stopped";
  detail?: string;
  /** Unix times. */
  startedAt: number;
  finishedAt?: number;
  steps: AgentStep[];
  /** Servers with an older agent that the run left alone, and why. */
  skipped: { hostId: number; hostName: string; reason: "offline" | "policy" | "by-hand" }[];
}

export interface LinuxServers {
  hosts: Host[];
  /** Missing when the agent port is turned off. */
  agentPort?: AgentPort;
  /** The newest patch run, if there ever was one. */
  patchRun?: PatchRun;
  /** The newest update of several agents since IBRAMENU started. */
  agentRun?: AgentRun;
}

export const listHosts = (signal?: AbortSignal) => send<LinuxServers>("GET", "/hosts", undefined, signal);

/** Makes the single-use code that adds one Linux server. */
export const newHostCode = () => send<{ code: string; expiresAt: number }>("POST", "/hosts/codes", {});

export const removeHost = (id: number) => send<object>("DELETE", `/hosts/${id}`);

/** One systemd service on a Linux server. */
export interface Service {
  /** Such as "nginx.service". */
  unit: string;
  description: string;
  /** "active", "inactive", "failed", "activating" and so on. */
  active: string;
  /** The detail, such as "running", "exited" or "dead". */
  sub: string;
}

/** Asks the server's agent now. Failed services come first. */
export const getServices = async (id: number, signal?: AbortSignal) =>
  (await send<{ services: Service[] }>("GET", `/hosts/${id}/services`, undefined, signal)).services;

export interface ServiceLog {
  unit: string;
  /** The latest lines, oldest first. */
  text: string;
  /** True if the start was left out because the text was too long. */
  cut: boolean;
}

export const getServiceLog = (id: number, unit: string, lines: number) =>
  send<ServiceLog>("GET", `/hosts/${id}/services/${encodeURIComponent(unit)}/log?lines=${lines}`);

/** One package update that a Linux server's package manager offers. */
export interface Update {
  name: string;
  /** Empty for a package that an update brings along as new. */
  current?: string;
  new: string;
  /** True if it comes from the security updates. */
  security?: boolean;
}

export interface UpdateList {
  updates: Update[];
  rebootRequired?: boolean;
  /** Unix time at which the server last fetched its package lists, or 0. */
  listsAt?: number;
  /** True while another program on the server uses the package manager. */
  busy?: boolean;
  /** True if an earlier install was stopped halfway, which blocks every install until it is finished. */
  interrupted?: boolean;
}

/** Asks the server's agent now. Nothing changes on the server. */
export const getUpdates = (id: number, signal?: AbortSignal) =>
  send<UpdateList>("GET", `/hosts/${id}/updates`, undefined, signal);

/** A change that IBRAMENU asked a Linux server for. */
export interface HostJob {
  id: number;
  hostId: number;
  hostName: string;
  user: string;
  action:
    | "install-updates"
    | "refresh-lists"
    | "finish-install"
    | "restart-service"
    | "update-agent"
    | "reboot"
    | "shutdown"
    | "docker-start"
    | "docker-stop"
    | "docker-restart"
    | "docker-project-start"
    | "docker-project-stop"
    | "docker-project-restart"
    | "docker-project-update"
    | "docker-images-remove"
    | "app-install"
    | "app-update"
    | "app-adopt"
    | "app-remove"
    | "app-remove-data"
    | "app-undo"
    | "app-point-remove";
  subject?: string;
  /** "unknown" means that IBRAMENU could not find out how it ended. */
  state: "queued" | "running" | "ok" | "failed" | "unknown";
  detail?: string;
  /** What the programs on the server printed. */
  output?: string;
  rebootRequired?: boolean;
  startedAt: number;
  finishedAt?: number;
}

export const getHostJobs = async (id: number, signal?: AbortSignal) =>
  (await send<{ jobs: HostJob[] }>("GET", `/hosts/${id}/jobs`, undefined, signal)).jobs;

export const fetchPackageLists = (id: number) => send<HostJob>("POST", `/hosts/${id}/updates/fetch`, {});

/** Finishes an install that was stopped halfway. It removes nothing and brings no newer version. */
export const finishInstall = (id: number) => send<HostJob>("POST", `/hosts/${id}/updates/finish`, {});

/** Installs exactly these versions. The server installs nothing if one is no longer on offer. */
export const installUpdates = (id: number, packages: { name: string; version: string }[]) =>
  send<HostJob>("POST", `/hosts/${id}/updates/install`, { packages });

export const restartService = (id: number, unit: string) =>
  send<HostJob>("POST", `/hosts/${id}/services/${encodeURIComponent(unit)}/restart`, {});

/** The servers are patched in the order given. */
export const startPatchRun = (servers: { hostId: number; packages: { name: string; version: string }[] }[]) =>
  send<PatchRun>("POST", "/patch-runs", { servers });

/** Lets the server that is being patched finish, and leaves the rest alone. */
export const stopPatchRun = (id: number) => send<object>("POST", `/patch-runs/${id}/stop`, {});

/**
 * Asks a server's agent to replace itself with the release that IBRAMENU
 * hands out. The agent takes it only if the project signed it and it is newer.
 */
/** Reboots a Linux server or shuts it down, through its agent. */
export const powerHost = (id: number, action: "reboot" | "shutdown") => send<HostJob>("POST", `/hosts/${id}/power`, { action });

export const updateAgent = (id: number) => send<HostJob>("POST", `/hosts/${id}/agent/update`, {});

/** Updates every agent that can be updated from here, one server at a time. */
export const updateAllAgents = () => send<AgentRun>("POST", "/hosts/agent-updates", {});

/** Lets the agent that is being updated finish, and leaves the rest alone. */
export const stopAgentUpdates = () => send<object>("POST", "/hosts/agent-updates/stop", {});

/** What a Linux server's Docker service is. */
export interface DockerFacts {
  /** False when the server has no Docker socket. */
  installed: boolean;
  /** False when there is a socket and nothing answers on it. */
  running: boolean;
  version?: string;
  storageDriver?: string;
  rootDir?: string;
  /** The version of the Compose plugin. Without it, images cannot be updated from here. */
  compose?: string;
  containers: number;
  containersRunning: number;
  images: number;
}

export interface ContainerPort {
  /** Empty and 0 for a port that is not published. */
  hostIp?: string;
  public?: number;
  private: number;
  type: string;
}

export interface Container {
  id: string;
  name: string;
  /** As it was asked for, such as "nginx:1.27". */
  image: string;
  state: "running" | "exited" | "created" | "paused" | "restarting" | "removing" | "dead" | "unknown";
  /** Docker's own words, such as "Up 3 hours (healthy)". */
  status: string;
  /** Missing for a container without a health check. */
  health?: "healthy" | "unhealthy" | "starting";
  /** Unix time. */
  created: number;
  ports?: ContainerPort[];
  networks?: string[];
  /** The Compose project that made it, if one did, and its service there. */
  project?: string;
  service?: string;
  projectDir?: string;
  projectFiles?: string;
}

export interface DockerView {
  facts: DockerFacts;
  /** Projects first and by name, then the containers without one. */
  containers: Container[];
  /** True if the server has more containers than are listed. */
  cut?: boolean;
}

/** One container in detail. Its environment and command are never read. */
export interface ContainerDetail extends Container {
  exitCode: number;
  error?: string;
  oomKilled?: boolean;
  /** Times as Docker writes them. */
  startedAt?: string;
  finishedAt?: string;
  restarts: number;
  restartPolicy?: string;
  failingChecks?: number;
  healthOutput?: string;
  privileged?: boolean;
  /** True if the container can reach the server's Docker socket. */
  dockerSocket?: boolean;
  networkMode?: string;
  mounts?: { type: string; source: string; destination: string; readOnly?: boolean }[];
  attachments?: { network: string; ip?: string }[];
}

export interface ContainerLog {
  id: string;
  /** The latest lines, oldest first, each with its time in front. */
  text: string;
  cut: boolean;
}

export interface DockerImage {
  id: string;
  /** Missing for an image that is left over from a build or an update. */
  tags?: string[];
  /** Bytes. */
  size: number;
  created: number;
  usedBy?: string[];
  /** The app whose restore point goes back to this image. Such an image is never removed. */
  keptFor?: string;
}

export interface DockerNetwork {
  id: string;
  name: string;
  driver: string;
  internal?: boolean;
  subnets?: string[];
  usedBy?: string[];
}

export interface DockerVolume {
  name: string;
  driver: string;
  mountpoint?: string;
  usedBy?: string[];
}

/** Whether a registry has other content under the name of an image. */
export interface ImageState {
  image: string;
  state: "current" | "update" | "unknown";
  /** Why it is unknown. */
  detail?: string;
  /** What the registry has now. An update is approved for exactly this. */
  digest?: string;
  containers: string[];
  projects: string[];
}

export type ContainerAction = "start" | "stop" | "restart";

/** Asks the server's agent now. */
export const getDocker = (id: number, signal?: AbortSignal) => send<DockerView>("GET", `/hosts/${id}/docker`, undefined, signal);

export const getContainer = (id: number, container: string) =>
  send<ContainerDetail>("GET", `/hosts/${id}/docker/containers/${encodeURIComponent(container)}`);

export const getContainerLog = (id: number, container: string, lines: number) =>
  send<ContainerLog>("GET", `/hosts/${id}/docker/containers/${encodeURIComponent(container)}/log?lines=${lines}`);

export const getDockerImages = async (id: number) =>
  (await send<{ images: DockerImage[] }>("GET", `/hosts/${id}/docker/images`)).images;

export const getDockerNetworks = async (id: number) =>
  (await send<{ networks: DockerNetwork[] }>("GET", `/hosts/${id}/docker/networks`)).networks;

export const getDockerVolumes = async (id: number) =>
  (await send<{ volumes: DockerVolume[] }>("GET", `/hosts/${id}/docker/volumes`)).volumes;

/** Lets the server ask the registries. Nothing is downloaded or changed. Updates come first. */
export const checkImages = async (id: number) =>
  (await send<{ images: ImageState[] }>("GET", `/hosts/${id}/docker/image-updates`)).images;

export const actOnContainer = (id: number, container: string, action: ContainerAction) =>
  send<HostJob>("POST", `/hosts/${id}/docker/containers/${encodeURIComponent(container)}/actions`, { action });

/** Starts, stops or restarts every container of one Compose project. */
export const actOnProject = (id: number, project: string, action: ContainerAction) =>
  send<HostJob>("POST", `/hosts/${id}/docker/projects/${encodeURIComponent(project)}/actions`, { action });

/**
 * Downloads exactly these images and makes the project's containers again
 * from them. The server changes nothing if a registry has something else by then.
 */
/** Removes images that nothing uses. The server looks again and keeps what is in use by then. */
export const removeImages = (id: number, ids: string[]) => send<HostJob>("POST", `/hosts/${id}/docker/images/remove`, { ids });

export const updateProject = (id: number, project: string, images: { image: string; digest: string }[]) =>
  send<HostJob>("POST", `/hosts/${id}/docker/projects/${encodeURIComponent(project)}/update`, { images });

export const setCreateToken = (id: number, tokenId: string, secret: string, allowMore?: boolean) =>
  send<ActionTokenAnswer>("PUT", `/proxmox/${id}/create-token`, { tokenId, secret, allowMore });

export const removeCreateToken = (id: number) => send<object>("DELETE", `/proxmox/${id}/create-token`);

/** A storage with its free space in bytes. */
export interface StorageChoice {
  name: string;
  free: number;
}

/** A template for virtual machines. Without a Cloud-Init drive it cannot be used. */
export interface VMTemplate {
  id: number;
  name: string;
  cloudInit: boolean;
  diskGb: number;
  cores: number;
  memoryMb: number;
  /** The template has the QEMU guest agent setting turned on. */
  guestAgent?: boolean;
  /** Its first network card has Proxmox's firewall turned on, or carries a VLAN tag. A new machine keeps both. */
  firewall?: boolean;
  vlan?: number;
}

/** A node that is online, and what a new guest on it can be made from. */
export interface CreateNode {
  name: string;
  cpus: number;
  maxMemoryMb: number;
  bridges: string[];
  containerStorage: StorageChoice[];
  vmStorage: StorageChoice[];
  containerTemplates: { volume: string; name: string }[];
  vmTemplates: VMTemplate[];
  /** What could not be read about this node. */
  problem?: string;
}

export interface CreateOptions {
  /** A free ID that Proxmox suggests. */
  nextId: number;
  nodes: CreateNode[];
}

export const getCreateOptions = (id: number, signal?: AbortSignal) =>
  send<CreateOptions>("GET", `/proxmox/${id}/create-options`, undefined, signal);

/** A container template that Proxmox offers for download. */
export interface Appliance {
  /** The name of its file, such as debian-13-standard_13.1-2_amd64.tar.zst. */
  template: string;
  os: string;
  version: string;
  /** "system" for plain operating systems, "turnkeylinux" or "mail" for images with an application. */
  section: string;
  headline: string;
}

/** What a node can download, and where to. */
export interface TemplateCatalogue {
  /** False while the create token lacks the privilege to download. */
  canDownload: boolean;
  /** The command that adds the privilege, for the shell of a Proxmox node. */
  command: string;
  /** The storages of the node that can hold templates. */
  storage: string[];
  templates: Appliance[];
}

export const getTemplateCatalogue = (id: number, node: string, signal?: AbortSignal) =>
  send<TemplateCatalogue>("GET", `/proxmox/${id}/nodes/${encodeURIComponent(node)}/templates`, undefined, signal);

/** Asks a node to download a container template. The job it returns is among the server's jobs until it ends. */
export const downloadTemplate = (id: number, node: string, storage: string, template: string) =>
  send<Job>("POST", `/proxmox/${id}/nodes/${encodeURIComponent(node)}/templates`, { storage, template });

/** The guest that a person asks for. */
export interface GuestSpec {
  kind: "container" | "vm";
  node: string;
  id: number;
  name: string;
  /** A container template's volume, or the ID of a VM template. */
  template: string;
  storage: string;
  diskGb: number;
  cores: number;
  memoryMb: number;
  bridge: string;
  /** "dhcp", or an address with its network size such as 192.0.2.50/24. */
  address: string;
  gateway?: string;
  dns?: string;
  /** The name to sign in with on a virtual machine. */
  login?: string;
  sshKey?: string;
  /** An optional password for the console of the new guest. Sent once, never returned. */
  password?: string;
  /** Virtual machines only: turn the QEMU guest agent setting on or off. Left out, it stays as the template has it. */
  guestAgent?: boolean;
  onBoot: boolean;
}

export interface CreateStep {
  name:
    | "create"
    | "clone"
    | "configure"
    | "resize"
    | "keyctl"
    | "start"
    | "address"
    | "agent"
    | "docker"
    | "key"
    | "apps"
    | "backup"
    | "stop"
    | "delete";
  /** "asking" waits for the person; "attention" is done, with something to look at. */
  state: "waiting" | "running" | "ok" | "skipped" | "failed" | "unknown" | "asking" | "attention" | "stopped";
  detail?: string;
}

/** What IBRAMENU does on a new server once it runs. */
export interface CreateSetup {
  /** What its agent may do: "read-only" or "manage". */
  level: "read-only" | "manage";
  docker: boolean;
  /** The address of this IBRAMENU as the new server reaches it. */
  server: string;
  /** The IDs of the apps to install once Docker is there, each with its default settings. */
  apps?: string[];
}

/** One request to create a guest, and how far it got. */
export interface CreateRun {
  id: number;
  connectionId: number;
  address: string;
  user: string;
  kind: "container" | "vm";
  node: string;
  guestId: number;
  name: string;
  /** A failed run waits for the person: try again, keep what there is, or remove it. */
  /** A paused run waits for something only the person can do. A kept run ended early, with the guest as it was. */
  state: "running" | "failed" | "paused" | "ok" | "kept" | "removing" | "removed";
  setup?: CreateSetup;
  /** Where the new server was found on the network. */
  hostAddress?: string;
  /** The new machine was given a console password. The password itself is never returned. */
  consolePassword?: boolean;
  /** The person may have to say where the new server is, and can correct it. */
  asksAddress?: boolean;
  /** The Linux server that the new guest became, once its agent is installed. */
  hostId?: number;
  /** How installing the chosen apps went. */
  appSet?: AppSet;
  startedAt: number;
  finishedAt?: number;
  steps: CreateStep[];
}

/** The latest runs. setupPort is the port agents call, and is left out when new servers cannot be set up. */
export const getCreateRuns = (signal?: AbortSignal) =>
  send<{ runs: CreateRun[]; setupPort?: string }>("GET", "/create-runs", undefined, signal);

export const startCreateRun = (connectionId: number, spec: GuestSpec, setup?: CreateSetup) =>
  send<CreateRun>("POST", "/create-runs", { connectionId, ...spec, setup });

/** Says where a new virtual machine is on the network, and lets its run go on. */
export const addressCreateRun = (id: number, address: string) =>
  send<CreateRun>("POST", `/create-runs/${id}/address`, { address });

/** Ends a run that stopped, and leaves the guest as it is. */
export const keepCreateRun = (id: number) => send<CreateRun>("POST", `/create-runs/${id}/keep`);

/** Stops a run that is under way, at the step it is on. What was made so far stays, and the run can go on, be kept or be removed. */
export const stopCreateRun = (id: number) => send<CreateRun>("POST", `/create-runs/${id}/stop`);

export const retryCreateRun = (id: number) => send<CreateRun>("POST", `/create-runs/${id}/retry`);

/** Deletes the guest that a failed run created. Needs its name and the password. */
export const removeCreateRun = (id: number, confirm: string, password: string) =>
  send<CreateRun>("POST", `/create-runs/${id}/remove`, { confirm, password });

/** A setting of an app that the person can choose. */
export interface CatalogueInput {
  name: string;
  type: "port" | "path" | "text" | "password" | "url" | "number" | "boolean" | "choice";
  label: string;
  help?: string;
  default?: string;
  /** The server works the default out, for example from its own address. */
  computed?: boolean;
  required?: boolean;
  choices?: string[];
  advanced?: boolean;
}

/** One app of the catalogue, as it is shown before installing. */
export interface CatalogueApp {
  id: string;
  name: string;
  summary: string;
  description?: string;
  category: string;
  website?: string;
  maintainers: string[];
  credits?: string[];
  architectures: string[];
  memoryMb?: number;
  /** Apps that must be installed first. */
  needs?: string[];
  /** Names the exact recipe. It goes back with an install, so that what is installed is what was shown. */
  recipe: string;
  images: string[];
  inputs: CatalogueInput[];
  /** What the passwords are for that are created on the server. */
  secrets?: string[];
  storage: { label: string; where: string; backup: boolean }[];
  /** Special access the app needs, each with the reason. */
  access: { type: string; value?: string; reason: string }[];
  hasWeb: boolean;
  /** What the person must have outside their own server, such as a domain name. */
  accounts?: string[];
  /** Names of apps it cannot be on a server together with. */
  conflicts?: string[];
  /** True for a recipe that nobody has started yet. */
  untested?: boolean;
  backupFirst?: boolean;
  upgradeNotes?: string;
  /** True if the app opens a port on the server, on every address the server has. */
  published?: boolean;
  /**
   * What someone who reaches a new install finds: no sign-in, a setup that makes the first
   * visitor the administrator, a password anyone can look up, or open sign-ups.
   */
  start?: "open" | "setup" | "password" | "signup";
  /** What to know straight after installing. */
  firstRun?: string;
  /** True if the app publishes ports of its own, so the address they listen on can be chosen. */
  binds?: boolean;
  /** True if scheduled app updates leave this app to a person. */
  updateByHand?: boolean;
  /** IBRAMENU 2 had this app, so an existing install can be taken over. */
  version2?: boolean;
  version2Notes?: string;
}

export const getCatalogue = async (signal?: AbortSignal) =>
  (await send<{ apps: CatalogueApp[] }>("GET", "/catalogue", undefined, signal)).apps;

/** A group of apps that go well together, to choose them in one go. */
export interface Bundle {
  id: string;
  name: string;
  summary: string;
  /** The IDs of its apps. */
  apps: string[];
}

/** The apps, and the bundles made of them. */
export const getCatalogueAndBundles = async (signal?: AbortSignal) => {
  const answer = await send<{ apps: CatalogueApp[]; bundles?: Bundle[] }>("GET", "/catalogue", undefined, signal);
  return { apps: answer.apps, bundles: answer.bundles ?? [] };
};

/** One app's turn when several are installed in one go. */
export interface AppSetItem {
  app: string;
  name: string;
  state: "waiting" | "installing" | "ok" | "failed" | "skipped";
  /** Why it wasn't installed, or what to know about one that was. */
  detail?: string;
  /** What to do straight after installing it. */
  firstRun?: string;
}

/** Several apps installed on one server, one after the other. One that fails doesn't stop the others. */
export interface AppSet {
  id: number;
  hostId: number;
  hostName: string;
  user: string;
  /** "partly" means that some apps were installed and some weren't. */
  state: "running" | "stopping" | "ok" | "partly" | "failed" | "stopped";
  detail?: string;
  startedAt: number;
  finishedAt?: number;
  items: AppSetItem[];
}

/** The newest set of a server, if it ever had one. */
export const getHostAppSet = async (id: number, signal?: AbortSignal) =>
  (await send<{ set: AppSet | null }>("GET", `/hosts/${id}/app-sets`, undefined, signal)).set ?? undefined;

/** Installs these apps with their default settings, from the recipes that were shown. */
export const startAppSet = (id: number, apps: { id: string; recipe: string }[]) => send<AppSet>("POST", `/hosts/${id}/app-sets`, { apps });

/** Lets the app that is being installed finish, and leaves the rest. */
export const stopAppSet = (id: number, set: number) => send<object>("POST", `/hosts/${id}/app-sets/${set}/stop`);

/** An app on a Linux server. */
export interface HostApp {
  id: string;
  name: string;
  /** "version-2": installed by IBRAMENU 2 and not taken over. "removed": containers gone, data kept. */
  state: "installed" | "failed" | "removed" | "version-2";
  folder: string;
  detail?: string;
  changedAt?: number;
  containers: number;
  running: number;
  /** Where its web interface answers. */
  address?: string;
  /** The settings it runs with, without passwords. */
  values?: Record<string, string>;
  /** The one address of the server that its ports listen on. Nothing means every address. */
  bind?: string;
  /** True if that address is the server itself, so no other device can open the app. */
  local?: boolean;
  updateReady?: boolean;
  // An update exists, and the server's agent must be updated before it can be installed.
  updateWaits?: boolean;
  /** Its restore points, newest first. */
  points?: AppPoint[];
}

/** What an app had at one moment: its version, its settings and, with data, a copy of its data. */
export interface AppPoint {
  id: string;
  createdAt: number;
  /** "update": saved before an update. "undo": saved before an undo. */
  reason: "update" | "undo";
  /** The images the app ran from at that moment. */
  images?: string[];
  data: boolean;
  /** The space it takes on the server. */
  bytes: number;
}

export interface HostApps {
  apps: HostApp[];
  /** Apps whose recipe in the server's agent is not the one in this IBRAMENU. */
  outdated: string[];
  /** What the server's own policy allows apps. */
  access: string[];
  folders: string[];
}

/** Asks the server's agent now. Nothing changes on the server. */
export const getHostApps = (id: number, signal?: AbortSignal) => send<HostApps>("GET", `/hosts/${id}/apps`, undefined, signal);

export type AppMode = "install" | "update" | "adopt";

/** What a change to an app would do, checked on the server itself. */
export interface AppPlan {
  app: string;
  mode: AppMode;
  /** False if a check says "stop". */
  ok: boolean;
  checks: { state: "ok" | "warning" | "stop"; text: string }[];
  folder: string;
  /** from: "chosen", "default", "kept", "version-2" or "new" (a password that will be created). */
  values: { name: string; value?: string; secret?: boolean; from: string }[];
  steps: string[];
  images?: string[];
  /** The folders that the app of IBRAMENU 2 uses now. */
  mounts?: string[];
  /** The addresses the server has, for the choice of which one the app listens on. */
  addresses?: string[];
}

export const planApp = (id: number, app: string, mode: AppMode, values: Record<string, string>, skipData = false) =>
  send<AppPlan>("POST", `/hosts/${id}/apps/${app}/plan`, skipData ? { mode, values, skipData } : { mode, values });

/** Installs, updates or takes over an app, with the recipe that was shown. */
export const applyApp = (id: number, app: string, mode: AppMode, recipe: string, values: Record<string, string>, skipData = false) =>
  send<HostJob>("POST", `/hosts/${id}/apps/${app}/apply`, skipData ? { mode, recipe, values, skipData } : { mode, recipe, values });

/** Puts an app back to a restore point. What it saved since then is lost, so this needs the password. */
export const undoApp = (id: number, app: string, point: string, password: string) =>
  send<HostJob>("POST", `/hosts/${id}/apps/${app}/undo`, { point, password });

/** Deletes one restore point of an app, which needs the password. */
export const removeAppPoint = (id: number, app: string, point: string, password: string) =>
  send<HostJob>("POST", `/hosts/${id}/apps/${app}/points/${point}/remove`, { password });

/** Removes an app's containers. Its data goes only with deleteData, which needs the password. */
export const removeApp = (id: number, app: string, deleteData: boolean, password?: string) =>
  send<HostJob>("POST", `/hosts/${id}/apps/${app}/remove`, { deleteData, password });

export interface AppStep {
  name: string;
  state: "waiting" | "running" | "ok" | "failed" | "skipped";
  output?: string;
}

/** The change to an app that is under way on a server, or the last one. */
export interface AppProgress {
  app?: string;
  mode?: string;
  running: boolean;
  steps: AppStep[];
  startedAt?: number;
}

export const getAppProgress = (id: number) => send<AppProgress>("GET", `/hosts/${id}/apps/progress`);

/** What a check can look at. */
export type CheckName = "health" | "updates" | "docker" | "proxmox";

/** A step of a workflow. They always run in this order. */
export type StepName = "snapshot" | "patch" | "apps" | "check";

/** What a person enters for a schedule. */
export interface ScheduleRequest {
  name: string;
  /** A check only looks. A patch installs waiting updates inside its window. A workflow chains steps on each server. */
  kind: "check" | "patch" | "workflow";
  /** A patch and a workflow are always saved turned off, whatever is sent here. */
  enabled: boolean;
  /** Days of the week: 0 is Sunday, 6 Saturday. */
  days: number[];
  /** The time of day as "HH:MM", in the time zone `zone`. */
  time: string;
  zone: string;
  checks: CheckName[];
  /** Every Linux server, also the ones added later. Otherwise `servers` lists the chosen ones, a patch in this order. */
  allServers: boolean;
  servers: number[];
  /** For a patch: how long after its start a further server may still be begun. */
  windowMinutes?: number;
  /** For a patch, and the updates of a workflow: install only security updates. */
  securityOnly?: boolean;
  /** For a workflow: what it does on each server. */
  steps?: StepName[];
  /** For a workflow: how many of its own snapshots stay on each guest. 0 keeps them all. */
  keepSnapshots?: number;
  /** For a workflow with the step "snapshot": a snapshot, a backup, or a snapshot where Proxmox can take one and a backup where it can't. */
  protect?: Protect;
  /** The storage in Proxmox that a workflow's backups go to. */
  backupStorage?: string;
}

export type Protect = "snapshot" | "backup" | "either";

export interface Schedule extends ScheduleRequest {
  id: number;
  /** Unix time of the next run. Left out while the schedule is off. */
  nextDue?: number;
  /** True when it names its servers and all of them were removed from IBRAMENU. It is off until servers are chosen. */
  noServers?: boolean;
  lastRun?: ScheduleRun;
}

export interface Finding {
  level: "attention" | "info" | "ok";
  check: CheckName | "patch" | "snapshot" | "apps";
  text: string;
}

/** What a check found. Nothing in it was changed by the check. */
export interface Report {
  systems: { kind: "linux" | "proxmox"; name: string; findings: Finding[] }[];
}

/** One time that a schedule ran, or should have run and did not. */
export interface ScheduleRun {
  id: number;
  scheduleId: number;
  scheduleName: string;
  kind: "check" | "patch" | "workflow";
  /** "schedule", or the name of the person who asked for it now. */
  startedBy: string;
  /** Unix times. */
  dueAt: number;
  startedAt: number;
  finishedAt?: number;
  /** "missed" and "skipped" never ran. */
  state: "running" | "ok" | "attention" | "failed" | "missed" | "skipped";
  detail?: string;
  attention: number;
  /** Still running long after it should have ended. An alert was sent, and nothing was stopped. */
  slow?: boolean;
  /** Only when one run is asked for. */
  report?: Report;
}

export interface Maintenance {
  schedules: Schedule[];
  runs: ScheduleRun[];
  /** The storage on the connected Proxmox servers that can hold backups. */
  backupStorages?: string[];
  /** The Linux servers that a schedule can name. */
  servers: {
    id: number;
    name: string;
    /** It allows changes to its system. */
    canPatch: boolean;
    /** The guest in Proxmox that it is, such as "web (100)". Left out: it matches none, so no snapshot can be taken. */
    guest?: string;
    /** Why Proxmox can't take a snapshot of that guest, with what to do about it. Left out: it can, or Proxmox didn't say. */
    noSnapshot?: string;
  }[];
}

export const listSchedules = (signal?: AbortSignal) => send<Maintenance>("GET", "/schedules", undefined, signal);

export const saveSchedule = (request: ScheduleRequest, id?: number) =>
  id ? send<Schedule>("PUT", `/schedules/${id}`, request) : send<Schedule>("POST", "/schedules", request);

/** Turning on a patch or a workflow needs the person's password again. */
export const switchSchedule = (id: number, enabled: boolean, password?: string) =>
  send<Schedule>("POST", `/schedules/${id}/enabled`, { enabled, password });

export const removeSchedule = (id: number) => send<object>("DELETE", `/schedules/${id}`);

/** Running a workflow needs the person's password again. A check needs none. */
export const runSchedule = (id: number, password?: string) => send<ScheduleRun>("POST", `/schedules/${id}/run`, { password });

export const getScheduleRun = (id: number, signal?: AbortSignal) => send<ScheduleRun>("GET", `/schedule-runs/${id}`, undefined, signal);

/**
 * The diagnostics file for a problem report: versions, counts and states, and nothing that
 * names this installation. The page shows it as it is, so its shape isn't spelled out here.
 */
export const getDiagnostics = (signal?: AbortSignal) => send<object>("GET", "/diagnostics", undefined, signal);

/** When IBRAMENU backs itself up to its backup folder, and how many backups it keeps there. */
export interface BackupPlan {
  enabled: boolean;
  /** Days of the week: 0 is Sunday, 6 Saturday. */
  days: number[];
  /** "HH:MM", in the time zone zone. */
  time: string;
  zone: string;
  keep: number;
}

/** One backup in the backup folder. */
export interface SavedBackup {
  name: string;
  size: number;
  /** Unix time it was made. */
  at: number;
}

/** The plan, with how the last backup went and what is in the folder. */
export interface ScheduledBackups extends BackupPlan {
  /** True once a backup password is saved for scheduled backups. */
  hasPassword: boolean;
  folder: string;
  /** True if the folder is on the same disk as IBRAMENU's data. */
  sameDisk: boolean;
  /** Unix time of the next backup. Missing while it is off. */
  nextDue?: number;
  /**
   * How the latest backup to the folder went. checked: it was read back and passed the checks of a
   * restore. retryAt: when a failed planned backup is tried again.
   */
  last?: { at: number; ok: boolean; detail?: string; name?: string; checked?: boolean; retryAt?: number };
  /** True when a planned backup is hours late and nothing says why. */
  overdue?: boolean;
  copies: SavedBackup[];
}

export interface BackupInfo {
  available: boolean;
  /** Missing where IBRAMENU can't back itself up on a schedule. */
  scheduled?: ScheduledBackups;
}

/** Whether this IBRAMENU can back itself up and restore a backup, and its scheduled backups. */
export const getBackupInfo = (signal?: AbortSignal) =>
  send<BackupInfo>("GET", "/backup", undefined, signal);

/** Changes the scheduled backups. An empty passphrase keeps the saved backup password. */
export const saveBackupPlan = (
  plan: BackupPlan,
  proof: { password: string; code: string },
  passphrase: string,
) =>
  send<BackupInfo>("PUT", "/backup/schedule", {
    ...plan,
    ...proof,
    passphrase,
  });

/** Makes a backup into the backup folder now. */
export const backUpNow = () => send<BackupInfo>("POST", "/backup/schedule/run");

/** Where a backup in the backup folder is downloaded from. */
export const savedBackupAddress = (name: string) =>
  `/api/v1/backup/saved/${encodeURIComponent(name)}`;

/** Reads the problem that the server explains, from an answer that isn't the expected one. */
async function problemOf(response: Response) {
  try {
    const { error } = (await response.json()) as { error?: string };
    if (error) return new Problem(error);
  } catch {
    // not JSON
  }
  return new Problem(`The server returned an error (HTTP ${response.status}).`);
}

const unreachable = "Can't reach the IBRAMENU server. Check that it's running, then try again.";

/**
 * Makes a backup of everything IBRAMENU keeps, encrypted with passphrase.
 * code is the two-factor code, for someone who uses them.
 */
export async function downloadBackup(password: string, code: string, passphrase: string) {
  let response: Response;
  try {
    response = await fetch("/api/v1/backup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ password, code, passphrase }),
    });
  } catch {
    throw new Problem(unreachable);
  }
  if (!response.ok) throw await problemOf(response);
  const name = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "ibramenu-backup.ibramenu";
  try {
    return { name, file: await response.blob() };
  } catch {
    throw new Problem("The download was interrupted. Try again.");
  }
}

/** What the server says about a backup it accepted. It restarts right after. */
export interface Restoring {
  state: "restarting";
  /** The IBRAMENU version that made the backup. */
  version: string;
  /** Unix time at which the backup was made. */
  created: number;
}

/**
 * Replaces everything IBRAMENU keeps with a backup. Someone who is signed in
 * proves it with their password (and two-factor code); a new installation
 * asks for its setup code instead.
 */
export async function restoreInstallation(
  file: Blob,
  passphrase: string,
  proof: { password: string; code: string } | { setupCode: string },
): Promise<Restoring> {
  // The server reads the fields in this order, and the file last.
  const form = new FormData();
  if ("setupCode" in proof) {
    form.append("code", proof.setupCode);
  } else {
    form.append("password", proof.password);
    form.append("code", proof.code);
  }
  form.append("passphrase", passphrase);
  form.append("file", file, "backup.ibramenu");
  let response: Response;
  try {
    response = await fetch("setupCode" in proof ? "/api/v1/setup/restore" : "/api/v1/restore", { method: "POST", body: form });
  } catch {
    throw new Problem(unreachable);
  }
  if (!response.ok) throw await problemOf(response);
  return (await response.json()) as Restoring;
}

/** True once the server answers again. */
export async function serverIsUp() {
  try {
    return (await fetch("/api/v1/health", { cache: "no-store" })).ok;
  } catch {
    return false;
  }
}

/** What an alert channel can be told about. */
export type AlertEvent = "backup" | "linux" | "proxmox" | "guest" | "disk" | "check" | "patch" | "app" | "certificate" | "signin" | "version" | "summary";

/** How email is sent. The password is never part of an answer. */
export interface EmailSettings {
  /** The mail server, such as smtp.gmail.com, and its port. */
  host: string;
  port: number;
  /** How the connection is protected. */
  security: "starttls" | "tls" | "none";
  /** Empty for a mail server that asks for no sign-in. */
  username: string;
  from: string;
  to: string[];
}

/** One alert on its way to one channel. */
export interface AlertDelivery {
  channel: string;
  state: "pending" | "sent" | "failed";
  /** Why the last attempt failed. */
  detail?: string;
  /** Unix time of the alert. */
  at?: number;
}

/** The kinds of place that alerts can be sent to. */
export type AlertKind = "discord" | "email" | "ntfy" | "telegram" | "webhook";

/** What a person enters to add or change an alert channel. */
export interface AlertChannelRequest {
  name: string;
  kind: AlertKind;
  enabled: boolean;
  events: AlertEvent[];
  /** For Discord and for a webhook. Left out, the saved one is kept. */
  webhook?: string;
  email?: EmailSettings;
  /** The mail server's password. Left out, the saved one is kept. */
  password?: string;
  /** For ntfy: the server. Left out or empty means ntfy.sh. */
  ntfy?: { server: string };
  /** For ntfy. Left out, the saved topic and access token are kept. */
  topic?: string;
  /** The access token of an ntfy topic, or the token of a Telegram bot. */
  token?: string;
  /** For Telegram: the chat that the bot writes to. */
  telegram?: { chat: string };
  /** The browser's time zone, for the weekly summary until someone chooses one. */
  zone?: string;
}

/** A place that alerts are sent to. What is secret about it is never part of an answer. */
export interface AlertChannel {
  id: number;
  name: string;
  kind: AlertKind;
  enabled: boolean;
  events: AlertEvent[];
  email?: EmailSettings;
  ntfy?: { server: string };
  telegram?: { chat: string };
  /** Where a webhook goes, without the rest of its address. */
  webhook?: { host: string };
  /** How the latest alert to this channel went. */
  last?: AlertDelivery;
}

/** An alert that was raised, with where it went. */
export interface Alert {
  id: number;
  /** Unix time. */
  at: number;
  kind: AlertEvent;
  /** "recovered" means that a problem is over, and "info" that nothing is wrong. */
  level: "problem" | "recovered" | "info";
  title: string;
  lines: string[];
  deliveries: AlertDelivery[];
}

/** Everything the Alerts page shows. */
export interface Alerts {
  channels: AlertChannel[];
  alerts: Alert[];
  settings: AlertSettings;
}

/** What all alerts share. */
export interface AlertSettings {
  /** Where people open IBRAMENU, which alerts link back to. Empty: no link. */
  address: string;
  /** The day of the weekly summary, 0 for Sunday, and its time, such as "08:00". */
  summaryDay: number;
  summaryTime: string;
  /** The time zone of that time. Empty: nobody chose one, and UTC is used. */
  zone: string;
}

export const saveAlertSettings = (settings: AlertSettings) => send<AlertSettings>("PUT", "/alerts/settings", settings);

/** Sends the weekly summary now, to the places that get it. */
export const sendSummaryNow = () => send<object>("POST", "/alerts/summary", {});

export const listAlerts = (signal?: AbortSignal) => send<Alerts>("GET", "/alerts", undefined, signal);

export const saveAlertChannel = (request: AlertChannelRequest, id?: number) =>
  send<AlertChannel>(id ? "PUT" : "POST", id ? `/alerts/channels/${id}` : "/alerts/channels", request);

export const removeAlertChannel = (id: number) => send<object>("DELETE", `/alerts/channels/${id}`);

/** A Telegram chat that a bot could write to. */
export interface TelegramChat {
  id: string;
  name: string;
}

/** Lists the chats that wrote to a Telegram bot lately. */
export const telegramChats = (token: string) => send<{ chats: TelegramChat[] }>("POST", "/alerts/telegram-chats", { token });

/** Sends a test message now. A failure says why, in words for the person. */
export const testAlertChannel = (id: number) => send<object>("POST", `/alerts/channels/${id}/test`, {});

/** A Proxmox Backup Server that IBRAMENU can read. */
export interface BackupServer {
  id: number;
  address: string;
  tokenId: string;
  /** The certificate that was confirmed by hand, if any. */
  fingerprint?: string;
  /** Filled in when the server answers. Otherwise, problem says why not. */
  version?: string;
  problem?: string;
  /** The server shows another certificate than the one that was confirmed. An administrator can confirm the new one. */
  certChanged?: boolean;
}

export const getBackupServerCertificate = (id: number, signal?: AbortSignal) =>
  send<SeenCertificate>("GET", `/backup-servers/${id}/certificate`, undefined, signal);

/** Accepts the certificate with this fingerprint for a connected Backup Server. Needs the password again. */
export const confirmBackupServerCertificate = (id: number, fingerprint: string, password: string) =>
  send<object>("POST", `/backup-servers/${id}/certificate`, { fingerprint, password });

export interface BackupServerRequest {
  address: string;
  tokenId: string;
  secret: string;
  fingerprint?: string;
  allowMore?: boolean;
}

/** Either the server is connected, or the person has to confirm something first. */
export type BackupServerAnswer =
  | { state: "connected"; connection: BackupServer }
  | { state: "confirm-certificate"; fingerprint: string }
  | { state: "confirm-rights"; rights: string[] };

export const listBackupServers = async (signal?: AbortSignal) =>
  (await send<{ connections: BackupServer[] }>("GET", "/backup-servers", undefined, signal)).connections;

export const addBackupServer = (request: BackupServerRequest) => send<BackupServerAnswer>("POST", "/backup-servers", request);

export const removeBackupServer = (id: number) => send<object>("DELETE", `/backup-servers/${id}`);

/** The last garbage collection of a datastore, which frees the space of deleted backups. */
export interface GarbageCollection {
  schedule?: string;
  nextRun?: number;
  /** When it last ended, as a Unix time. Missing if it never ran. */
  lastRun?: number;
  lastState?: string;
  failed?: boolean;
  removedBytes: number;
  pendingBytes: number;
  /** The size of all backups as their guests see them, and what they take on disk. */
  dataBytes: number;
  diskBytes: number;
  /** Damaged pieces of backups that are still there. */
  badChunks: number;
}

/** A verification or prune job of a datastore. */
export interface DatastoreJob {
  id: string;
  namespace?: string;
  comment?: string;
  schedule?: string;
  disabled?: boolean;
  nextRun?: number;
  lastRun?: number;
  lastState?: string;
  failed?: boolean;
  /** What a prune job keeps, such as "7 daily, 4 weekly". */
  keep?: string;
  /** After how many days a verification job checks a backup again. */
  reverifyDays?: number;
}

export interface Datastore {
  name: string;
  comment?: string;
  /** Set while the datastore is in maintenance mode, such as "read-only". */
  maintenance?: string;
  /** Why the server could not read the datastore. */
  problem?: string;
  /** In bytes. All 0 if the token may not see the use. */
  total: number;
  used: number;
  available: number;
  /** The server's estimate of when the datastore is full, as a Unix time. */
  fullAt?: number;
  gc?: GarbageCollection;
  verifyJobs: DatastoreJob[];
  pruneJobs: DatastoreJob[];
}

/** Something the backup server did that ended with an error. */
export interface BackupServerTask {
  upid: string;
  kind: string;
  subject?: string;
  user: string;
  startedAt: number;
  endedAt: number;
  status: string;
}

export interface BackupServerFinding {
  level: "attention" | "info";
  text: string;
  datastore?: string;
}

export interface BackupServerOverview {
  datastores: Datastore[];
  /** From the last seven days, newest first. */
  failedTasks: BackupServerTask[];
  findings: BackupServerFinding[];
  /** The parts that the token may not read: "jobs" or "tasks". */
  unread?: ("jobs" | "tasks")[];
}

export const getBackupServerOverview = (id: number, signal?: AbortSignal) =>
  send<BackupServerOverview>("GET", `/backup-servers/${id}/overview`, undefined, signal);

/** One backup on a backup server. */
export interface BackupSnapshot {
  time: number;
  size?: number;
  /** Missing if it was never verified. */
  verify?: "ok" | "failed";
  verifiedAt?: number;
  /** Protected backups are never pruned. */
  protected?: boolean;
  encrypted?: boolean;
  note?: string;
}

/** Every backup of one guest or one computer. */
export interface BackupGroup {
  namespace?: string;
  kind: "vm" | "ct" | "host";
  /** The guest's number in Proxmox VE, or the name of a computer. */
  id: string;
  owner?: string;
  /** The first line of the newest backup's notes: usually the guest's name. */
  note?: string;
  count: number;
  lastBackup: number;
  verified: number;
  failed: number;
  unverified: number;
  /** Newest first. At most 100, even when count is higher. */
  snapshots: BackupSnapshot[];
}

export interface DatastoreContents {
  groups: BackupGroup[];
  snapshots: number;
  verified: number;
  failed: number;
  unverified: number;
  /** Namespaces that could not be read. */
  skipped?: string[];
}

export const getDatastoreContents = (id: number, store: string, signal?: AbortSignal) =>
  send<DatastoreContents>("GET", `/backup-servers/${id}/datastores/${encodeURIComponent(store)}/backups`, undefined, signal);

/** One moment of a usage graph: the time, then each value as a part (1 is all of it), or null if unknown. */
export type UsagePoint = [at: number, cpu: number | null, memory: number | null, disk: number | null];

/** The history of one node, guest, storage or Linux server. */
export interface UsageSeries {
  kind: "node" | "guest" | "storage" | "linux";
  ref: string;
  name: string;
  points: UsagePoint[];
}

export interface UsageHistory {
  /** Unix times: the graphs cover this time. */
  from: number;
  to: number;
  /** Seconds between two points. Where points are further apart, nothing was recorded in between. */
  step: number;
  series: UsageSeries[];
}

/** How far back the graphs go, in hours: a day or a week. */
export type UsageHours = 24 | 168;

/** What of a Proxmox server the graphs show: its nodes, its storage, or one guest. */
export type UsageSubject = "nodes" | "storage" | { guest: number };

export const getProxmoxUsage = (id: number, subject: UsageSubject, hours: UsageHours, signal?: AbortSignal) =>
  send<UsageHistory>(
    "GET",
    `/proxmox/${id}/usage?hours=${hours}&` + (typeof subject === "string" ? `show=${subject}` : `show=guest&guest=${subject.guest}`),
    undefined,
    signal,
  );

export const getHostUsage = (id: number, hours: UsageHours, signal?: AbortSignal) =>
  send<UsageHistory>("GET", `/hosts/${id}/usage?hours=${hours}`, undefined, signal);

/** One thing about a server that is worth a line on the home page. */
export interface OverviewIssue {
  level: "attention" | "info";
  area: "health" | "updates" | "docker" | "backups";
  text: string;
  /** What can be done about it from the server's page. */
  fix?: "reboot";
}

/** A Linux server at a glance. A number the server doesn't allow to be read is left out. */
export interface OverviewLinux {
  id: number;
  name: string;
  os?: string;
  connected: boolean;
  lastSeen: number;
  level: "attention" | "info" | "ok";
  /** The part of its disk in use, from 0 to 1. */
  disk?: number;
  rebootRequired?: boolean;
  updates?: number;
  security?: number;
  failedServices?: number;
  containers?: number;
  /** Containers that are unhealthy or keep restarting. */
  troubled?: number;
  issues: OverviewIssue[];
}

/** A Proxmox server at a glance. */
export interface OverviewProxmox {
  id: number;
  name: string;
  reachable: boolean;
  version?: string;
  level: "attention" | "info" | "ok";
  nodes: number;
  nodesOnline: number;
  /** Virtual machines and containers, without templates. */
  guests: number;
  guestsRunning: number;
  /** False when the backup jobs couldn't be read. */
  backupsKnown: boolean;
  backupJobs: number;
  nextBackup?: number;
  /** Guests that no backup job covers. */
  unprotected: number;
  /** When the latest backup that worked ended. */
  lastBackup?: number;
  failedBackups: number;
  /** Pending updates of Proxmox itself on its nodes. Left out when none could be read, which isn't "none". */
  updates?: number;
  /** For each node whose updates Proxmox doesn't show to IBRAMENU: why, and what to do. */
  updateNotes: string[];
  issues: OverviewIssue[];
}

/** Everything the home page shows. */
export interface Overview {
  /** Missing while every agent is up to date. ready counts those that can be updated from the Linux servers page now. */
  agents?: { outdated: number; ready: number; version: string };
  /** Missing while every alert got to its places. waiting: still tried. failed: given up in the last day. */
  alerts?: { waiting: number; failed: number };
  at: number;
  linux: OverviewLinux[];
  proxmox: OverviewProxmox[];
  lastCheck?: { runId: number; name: string; finishedAt: number; attention: number };
  /**
   * What the last start ended instead of going on with it: after a backup was restored, or after
   * IBRAMENU was off for over an hour (from is when it last ran). Missing after three days.
   */
  interrupted?: { at: number; from?: number; restored?: boolean; ended: string[] };
  /** What ran by itself in the last day. Missing when nothing did and IBRAMENU's own backup has nothing to say. */
  automation?: { runs: NightRun[]; more?: number; backup?: OwnBackup };
  /** The Linux servers that wait for an administrator to say which Proxmox guest they are. Missing: none. */
  guestQuestions?: string[];
}

/** A scheduled check, patch window or workflow that ran in the last day, is running, or didn't run. */
export interface NightRun {
  runId: number;
  name: string;
  kind: "check" | "patch" | "workflow";
  state: ScheduleRun["state"];
  detail?: string;
  /** When it ended, or began if it is still running. */
  at: number;
  attention: number;
  /** Still running long after it should have ended. */
  slow?: boolean;
  /** A person started it with Run now. */
  byHand?: boolean;
}

/** The latest backup of IBRAMENU to its folder: made in the last day, failed, or overdue. */
export interface OwnBackup {
  /** Missing if no backup was ever tried. */
  at?: number;
  ok: boolean;
  checked?: boolean;
  detail?: string;
  retryAt?: number;
  overdue?: boolean;
}

export const getOverview = (signal?: AbortSignal) => send<Overview>("GET", "/overview", undefined, signal);

/**
 * How far a person is with the first look around. "new": the tour opens.
 * "guide": the tour is over, and the home page lists what is left to set up.
 * "done": neither is shown.
 */
export type TourState = "new" | "guide" | "done";

/** One thing worth setting up on a new installation. */
export interface TourStep {
  id: "server" | "two-factor" | "schedule" | "alerts" | "backup";
  done: boolean;
}

export interface Tour {
  state: TourState;
  /** What is left to set up. Empty for anyone who isn't an administrator. */
  steps: TourStep[];
}

export const getTour = (signal?: AbortSignal) => send<Tour>("GET", "/tour", undefined, signal);

/** Remembers that the person finished, hid or restarted the tour. */
export const setTour = (state: TourState) => send<Tour>("PUT", "/tour", { state });
