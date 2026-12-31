import { appState } from "./AppsPage";
import { getCatalogue, getDocker, getHostApps, getInventory, listHosts, listProxmox, type Connection, type Guest, type Host } from "./api";
import { containerState } from "./DockerPanel";
import { powerActions } from "./HostPower";
import type { Role } from "./Role";
import { matches } from "./TableTools";

/**
 * What the quick search looks through. Everything is read with the same
 * requests the pages make, so a person finds only what their role may see,
 * and nothing new is asked of the server.
 *
 * An entry never changes anything by itself. It leads to a page, to a list
 * that already shows the right row, or to the question a page asks before it
 * restarts or shuts something down.
 */
export type Group = "pages" | "guests" | "servers" | "containers" | "apps" | "actions";

/** What each group is called above its results, in the order they are shown when all else is equal. */
export const groupWords: Record<Group, string> = {
  pages: "Pages",
  guests: "Virtual machines and containers",
  servers: "Servers",
  containers: "Docker containers",
  apps: "Apps",
  actions: "Actions",
};

export interface Found {
  /** Tells entries apart. */
  key: string;
  group: Group;
  title: string;
  /** What and where it is, such as "VM 105 on pve1". */
  detail?: string;
  /** How it is, such as "Running". */
  state?: string;
  tone?: "good" | "bad";
  /** More words it can be found by. */
  words?: string;
  /** The address in IBRAMENU that it leads to. */
  to?: string;
  /** An address outside IBRAMENU, such as an app's own web interface. It opens in a new tab. */
  outside?: string;
  /** What the list at that address is told to show: the name of what was kept, and its value. See remember.ts. */
  hand?: [name: string, value: string | number][];
  /** Signs the person out. */
  signOut?: boolean;
  /** Shown before anything is typed. */
  common?: boolean;
}

/** A page of the menu, as the app lists them. */
export interface PageEntry {
  to: string;
  name: string;
  /** The menu entry it is a tab of, if any. */
  under?: string;
}

/** The pages, and what a person commonly starts from the menu. They need no request. */
export function fixedEntries(pages: PageEntry[], role: Role): Found[] {
  const admin = role === "admin";
  const found: Found[] = pages.map((page) => ({
    key: `page ${page.to}`,
    group: "pages",
    title: page.name,
    detail: page.under,
    to: page.to,
    common: true,
  }));
  const action = (title: string, to: string, words: string, common = false): Found => ({ key: `action ${title}`, group: "actions", title, to, words, common });
  if (admin) {
    found.push(
      action("Create a VM or container", "/create", "new virtual machine lxc guest clone template", true),
      action("Install an app", "/apps", "catalogue add docker compose", true),
      action("Add a Linux server", "/linux#add", "connect agent install new host", true),
      action("Connect a Proxmox server", "/proxmox#add", "add new token"),
      action("Connect a Backup Server", "/backup-server#add", "add new pbs proxmox backup server"),
      action("Schedule a check or a workflow", "/maintenance", "add new maintenance patch window automatic"),
      action("Set up alerts", "/alerts", "email discord notify notifications channel"),
      action("Back up IBRAMENU", "/backup", "download save restore settings"),
      action("Add a person", "/account", "user account role viewer operator administrator invite"),
    );
  }
  found.push(
    action("Change your password", "/account", "account security"),
    action("Set up two-factor sign-in", "/account", "2fa totp authenticator security recovery codes"),
    action("Report a problem or send feedback", "/help", "bug issue idea request an app support troubleshooting diagnostics file discord something goes wrong"),
    { key: "action sign out", group: "actions", title: "Sign out", words: "log out leave", signOut: true },
  );
  return found;
}

const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);
const proxmoxName = (connection: Connection) => connection.address.replace("https://", "");

function guestEntries(connection: Connection, guests: Guest[], several: boolean, role: Role): Found[] {
  const found: Found[] = [];
  const where = several ? `, ${proxmoxName(connection)}` : "";
  for (const guest of guests) {
    const name = guest.name || String(guest.id);
    const kind = guest.kind === "vm" ? "VM" : "Container";
    const at = `/proxmox/${connection.id}/${guest.id}`;
    const running = guest.status === "running";
    found.push({
      key: `guest ${connection.id} ${guest.id}`,
      group: "guests",
      title: name,
      detail: `${kind} ${guest.id} on ${guest.node}${where}`,
      state: guest.template ? "Template" : capital(guest.status),
      tone: running ? "good" : undefined,
      words: guest.kind === "vm" ? "virtual machine proxmox" : "lxc proxmox",
      to: at,
    });
    // What needs the action token is only offered where the page offers it too.
    if (!connection.actionTokenId || guest.template || guest.status === "unknown") continue;
    const label = `${kind} ${guest.id} on ${guest.node}${where}`;
    // A guest that is also a Linux server is rebooted and shut down from that server's tile.
    if (role !== "viewer" && running && guest.hostId === undefined) {
      found.push(
        { key: `guest ${connection.id} ${guest.id} reboot`, group: "actions", title: `Restart ${name}`, detail: label, words: "reboot", to: `${at}/reboot` },
        { key: `guest ${connection.id} ${guest.id} shutdown`, group: "actions", title: `Shut down ${name}`, detail: label, words: "stop power off", to: `${at}/shutdown` },
      );
    }
    found.push(
      { key: `guest ${connection.id} ${guest.id} snapshots`, group: "actions", title: `Snapshots of ${name}`, detail: label, words: "roll back", to: `${at}/snapshots` },
      { key: `guest ${connection.id} ${guest.id} backups`, group: "actions", title: `Backups of ${name}`, detail: label, words: "restore back up", to: `${at}/backups` },
    );
  }
  return found;
}

function hostEntries(host: Host, role: Role): Found[] {
  const at = `/linux/${host.id}`;
  const found: Found[] = [
    {
      key: `host ${host.id}`,
      group: "servers",
      title: host.name,
      detail: host.facts?.os ? `Linux server, ${host.facts.os}` : "Linux server",
      state: host.connected ? "Connected" : "Offline",
      tone: host.connected ? "good" : "bad",
      to: at,
    },
  ];
  const action = (what: string, title: string, words: string): Found => ({
    key: `host ${host.id} ${what}`,
    group: "actions",
    title,
    detail: "Linux server",
    words,
    to: `${at}/${what}`,
  });
  if (role !== "viewer") {
    const power = powerActions(host);
    if (power.includes("reboot")) found.push(action("reboot", `Reboot ${host.name}`, "restart power"));
    if (power.includes("shutdown")) found.push(action("shutdown", `Shut down ${host.name}`, "stop power off"));
  }
  // A panel that the server's own policy turns off isn't offered, as on its tile.
  if (host.connected && host.limits) {
    if (host.limits.system !== "off") {
      found.push(action("updates", `Pending updates on ${host.name}`, "packages apt upgrade patch install"));
      found.push(action("usage", `Usage of ${host.name}`, "graphs cpu memory disk history"));
    }
    if (host.limits.services !== "off") found.push(action("services", `Services on ${host.name}`, "systemd units logs restart"));
    if (host.limits.docker !== "off") found.push(action("docker", `Docker on ${host.name}`, "containers images compose volumes networks"));
  }
  return found;
}

/** Whether a server lets IBRAMENU see its Docker. */
const hasDocker = (host: Host) => host.connected && !!host.limits && host.limits.docker !== "off";

async function dockerEntries(host: Host, signal: AbortSignal): Promise<Found[]> {
  const view = await getDocker(host.id, signal);
  return view.containers.map((container) => {
    const state = containerState(container);
    return {
      key: `container ${host.id} ${container.id}`,
      group: "containers" as const,
      title: container.name,
      detail: container.project ? `On ${host.name}, Compose project ${container.project}` : `On ${host.name}`,
      state: state.words,
      tone: state.tone,
      words: `docker ${container.image}`,
      to: `/linux/${host.id}/docker`,
      // The server's list of containers opens with this one found.
      hand: [
        [`words docker ${host.id}`, container.name],
        [`view docker ${host.id}`, "all"],
      ],
    };
  });
}

async function installedEntries(host: Host, signal: AbortSignal): Promise<Found[]> {
  const found: Found[] = [];
  for (const app of (await getHostApps(host.id, signal)).apps) {
    const state = appState(app);
    const hand: Found["hand"] = [
      ["server apps", host.id],
      ["words apps", app.name],
      ["category apps", ""],
    ];
    found.push({
      key: `installed ${host.id} ${app.id}`,
      group: "apps",
      title: app.name,
      detail: `On ${host.name}`,
      state: state.words,
      tone: state.tone,
      words: "installed app",
      to: "/apps",
      hand,
    });
    // Only a web address is offered as a link.
    if (app.address && /^https?:\/\//.test(app.address) && app.state === "installed") {
      found.push({
        key: `open ${host.id} ${app.id}`,
        group: "actions",
        title: `Open ${app.name}`,
        detail: `${app.address.replace(/^https?:\/\//, "")}, in a new tab`,
        words: `web interface launch ${host.name}`,
        outside: app.address,
      });
    }
  }
  return found;
}

export interface Reading {
  /** Ends the requests that are still on their way. */
  stop: () => void;
  /** Settles when everything has been asked. */
  done: Promise<void>;
}

/**
 * Reads everything that can be searched. What arrives is handed over at once, so the first
 * results show while slower servers are still answering. A server that doesn't answer is
 * counted, and the rest is still found.
 */
export function readEntries(role: Role, onFound: (found: Found[]) => void, onMissed: (what: string) => void): Reading {
  const controller = new AbortController();
  const signal = controller.signal;
  const give = (found: Found[]) => {
    if (!signal.aborted && found.length > 0) onFound(found);
  };
  const miss = (what: string) => () => {
    if (!signal.aborted) onMissed(what);
  };

  const proxmox = listProxmox(signal)
    .then((connections) => {
      give(
        connections.map((connection) => ({
          key: `proxmox ${connection.id}`,
          group: "servers" as const,
          title: proxmoxName(connection),
          detail: connection.version ? `Proxmox server, version ${connection.version}` : "Proxmox server",
          state: connection.problem ? "Offline" : "Connected",
          tone: connection.problem ? ("bad" as const) : ("good" as const),
          to: `/proxmox/${connection.id}`,
        })),
      );
      const reachable = connections.filter((connection) => !connection.problem);
      return Promise.all(
        reachable.map((connection) =>
          getInventory(connection.id, signal)
            .then((inventory) => give(guestEntries(connection, inventory.guests, connections.length > 1, role)))
            .catch(miss(proxmoxName(connection))),
        ),
      );
    })
    .catch(miss("Proxmox"));

  const linux = listHosts(signal)
    .then((servers) => {
      give(servers.hosts.flatMap((host) => hostEntries(host, role)));
      return Promise.all(
        servers.hosts.filter(hasDocker).flatMap((host) => [
          dockerEntries(host, signal).then(give).catch(miss(host.name)),
          installedEntries(host, signal).then(give).catch(miss(host.name)),
        ]),
      );
    })
    .catch(miss("Linux servers"));

  const catalogue = getCatalogue(signal)
    .then((apps) =>
      give(
        apps.map((app) => ({
          key: `app ${app.id}`,
          group: "apps" as const,
          title: app.name,
          detail: app.summary,
          words: `catalogue ${app.category} install`,
          to: "/apps",
          hand: [
            ["words apps", app.name],
            ["category apps", ""],
          ] as Found["hand"],
        })),
      ),
    )
    .catch(miss("the app catalogue"));

  return { stop: () => controller.abort(), done: Promise.all([proxmox, linux, catalogue]).then(() => undefined) };
}

/** How many results one group shows at most. Typing more narrows it down. */
const most = 6;

/** How well an entry fits what was typed: lower is better, undefined is no match. */
function fit(entry: Found, typed: string): number | undefined {
  if (!matches(typed, entry.title, entry.detail, entry.state, entry.words)) return undefined;
  const title = entry.title.toLowerCase();
  const all = typed.trim().toLowerCase();
  const first = all.split(/\s+/)[0] ?? "";
  if (title === all) return 0;
  if (title.startsWith(all)) return 1;
  if (title.split(/[\s\-_.]+/).some((word) => word.startsWith(first))) return 2;
  if (title.includes(first)) return 3;
  return 4; // found by its place, its state or its other words
}

export interface ResultGroup {
  group: Group;
  entries: Found[];
}

/**
 * The results for what was typed, in groups. The group with the best match comes first.
 * Before anything is typed, it is the common actions and the pages: the menu.
 */
export function results(entries: Found[], typed: string): ResultGroup[] {
  const order = Object.keys(groupWords) as Group[];
  if (typed.trim() === "") {
    return (["actions", "pages"] as const)
      .map((group) => ({ group, entries: entries.filter((entry) => entry.group === group && entry.common) }))
      .filter((one) => one.entries.length > 0);
  }
  const groups = new Map<Group, { entry: Found; fit: number }[]>();
  for (const entry of entries) {
    const how = fit(entry, typed);
    if (how === undefined) continue;
    groups.set(entry.group, [...(groups.get(entry.group) ?? []), { entry, fit: how }]);
  }
  return [...groups.entries()]
    .map(([group, list]) => {
      list.sort((a, b) => a.fit - b.fit || a.entry.title.localeCompare(b.entry.title, undefined, { numeric: true, sensitivity: "base" }));
      return { group, best: list[0]?.fit ?? 9, entries: list.slice(0, most).map((one) => one.entry) };
    })
    .sort((a, b) => a.best - b.best || order.indexOf(a.group) - order.indexOf(b.group))
    .map(({ group, entries: list }) => ({ group, entries: list }));
}
