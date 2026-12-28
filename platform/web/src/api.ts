export type Session =
  | { state: "setup" }
  | { state: "signed-out" }
  | { state: "signed-in"; name: string; version: string };

/** A problem that the server explains in words meant for the person. */
export class Problem extends Error {}

async function send<T>(method: string, path: string, body?: object, signal?: AbortSignal): Promise<T> {
  let response: Response;
  let answer: unknown;
  try {
    response = await fetch(`/api/v1${path}`, {
      method,
      signal,
      headers: body && { "Content-Type": "application/json" },
      body: body && JSON.stringify(body),
    });
    answer = await response.json();
  } catch {
    throw new Problem("The server does not answer. Check that it is running, then try again.");
  }
  if (!response.ok) {
    const { error } = answer as { error?: string };
    throw new Problem(error ?? `The server answered with code ${response.status}.`);
  }
  return answer as T;
}

export const getSession = (signal?: AbortSignal) => send<Session>("GET", "/session", undefined, signal);

export const setUp = (code: string, name: string, password: string) =>
  send<Session>("POST", "/setup", { code, name, password });

export const signIn = (name: string, password: string) =>
  send<Session>("POST", "/session", { name, password });

export const signOut = () => send<Session>("DELETE", "/session");

/** A Proxmox server that IBRAMENU can read. */
export interface Connection {
  id: number;
  address: string;
  tokenId: string;
  /** The certificate that was confirmed by hand, if any. */
  fingerprint?: string;
  /** Filled in when the server answers. Otherwise, problem says why not. */
  version?: string;
  problem?: string;
}

export interface ProxmoxRequest {
  address: string;
  tokenId: string;
  secret: string;
  fingerprint?: string;
  allowChanges?: boolean;
}

/** Either the server is connected, or the person has to confirm something first. */
export type ProxmoxAnswer =
  | { state: "connected"; connection: Connection }
  | { state: "confirm-certificate"; fingerprint: string }
  | { state: "confirm-rights"; rights: string[] };

export const listProxmox = async (signal?: AbortSignal) =>
  (await send<{ connections: Connection[] }>("GET", "/proxmox", undefined, signal)).connections;

export const addProxmox = (request: ProxmoxRequest) => send<ProxmoxAnswer>("POST", "/proxmox", request);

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
  /** True if no backup job covers the guest. */
  noBackup: boolean;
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
