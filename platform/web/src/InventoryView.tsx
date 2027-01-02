import { noteAddress, numberAt, parts } from "./address";
import { PageLink } from "./PageLink";
import { because, Outcome, outcomeOf, type OutcomeState, type OutcomeWords } from "./Outcome";
import { Question } from "./Question";
import { useNarrow } from "./phoneTables";
import { useCan } from "./Role";
import { StopJob } from "./StopJob";
import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  actOnGuest,
  getInventory,
  getJobs,
  restoreBackup,
  type Action,
  type ActionDetails,
  type Guest,
  type Inventory,
  type Job,
} from "./api";
import { BackupsPanel } from "./BackupsPanel";
import { ResizePanel } from "./ResizePanel";
import { SnapshotsPanel } from "./SnapshotsPanel";
import { ProxmoxUsage } from "./Usage";
import { formatPart, formatTime, formatUptime, formatUse } from "./format";
import { useRemembered } from "./remember";
import {
  matches,
  NoMatch,
  SortHeading,
  TableTools,
  useSort,
  useTableTools,
  type Sort,
} from "./TableTools";

const refreshEvery = 30_000; // milliseconds
const jobsEvery = 2_000; // while an action runs

/** What each action is called, and what the person is told before it happens. */
export const actionWords: Record<
  Action,
  { button: string; done: string; warning?: string }
> = {
  start: { button: "Start", done: "Start" },
  shutdown: {
    button: "Shut down",
    done: "Shut down",
    warning: "Everything running in it stops until you start it again.",
  },
  reboot: {
    button: "Restart",
    done: "Restart",
    warning: "Everything running in it is interrupted while it restarts.",
  },
  stop: {
    button: "Stop",
    done: "Stop",
    warning:
      "This is like pulling the power cord: unsaved work can be lost. Try Shut down first, and only use Stop if that doesn't work.",
  },
  snapshot: { button: "Take snapshot", done: "Take snapshot" },
  rollback: { button: "Roll back", done: "Roll back to" },
  "delete-snapshot": { button: "Delete", done: "Delete snapshot" },
  backup: { button: "Back up now", done: "Back up to" },
  restore: { button: "Restore", done: "Restore a backup as new guest" },
  resize: { button: "Resize", done: "Resize" },
  "download-template": { button: "Download", done: "Download template" },
};

/** For each guest, by its ID: the job that its row follows, or why the server refused. */
interface Asked {
  [guest: number]: { job?: number; refused?: string };
}

/** What a guest's row or panel says while an action runs and once it has ended. */
const powerWords: Partial<Record<Action, OutcomeWords>> = {
  snapshot: { working: "Taking the snapshot…", done: "Snapshot taken", failed: "Couldn't take the snapshot" },
  rollback: { working: "Rolling back…", done: "Rolled back", failed: "Couldn't roll back" },
  "delete-snapshot": { working: "Deleting the snapshot…", done: "Snapshot deleted", failed: "Couldn't delete the snapshot" },
  backup: { working: "Backing up…", done: "Backup made", failed: "Couldn't make the backup" },
  restore: { working: "Restoring as a new guest…", done: "Restored as a new guest", failed: "Couldn't restore the backup" },
  start: { working: "Starting…", done: "Started", failed: "Couldn't start it" },
  shutdown: { working: "Shutting down…", done: "Shut down", failed: "Couldn't shut it down" },
  reboot: { working: "Restarting…", done: "Restarted", failed: "Couldn't restart it" },
  stop: { working: "Stopping…", done: "Stopped", failed: "Couldn't stop it" },
};

/** What the person is told as well before an action on the guest that IBRAMENU itself runs in. */
export const selfWords: Partial<Record<Action, string>> = {
  shutdown:
    "IBRAMENU runs in this guest. Once it's shut down, you can only start it again from Proxmox.",
  stop: "IBRAMENU runs in this guest. Once it's stopped, you can only start it again from Proxmox.",
  reboot:
    "IBRAMENU runs in this guest, so it goes offline too until the guest is back.",
};

/**
 * Where the Proxmox web interface shows a guest or a node, in the form Proxmox
 * itself writes into the address bar when one is chosen.
 */
export function inProxmox(
  address: string,
  what: "vm" | "container" | "node",
  name: number | string,
): string {
  const kind = what === "vm" ? "qemu" : what === "container" ? "lxc" : "node";
  return `${address}/#v1:0:=${kind}%2F${encodeURIComponent(name)}:4::::::`;
}

/** What can be open for one guest above the table. */
type PanelKind = "snapshots" | "backups" | "resize";

interface InventoryProps {
  id: number;
  /** The address of the Proxmox server, such as https://pve.example.com:8006. Guests and nodes link to it. */
  address?: string;
  /** True if the server has an action token, so guests can be started and stopped. */
  canAct?: boolean;
  /** True if the server has a create token, so backups can be restored as new guests. */
  canCreate?: boolean;
}

/** Shows what one Proxmox server holds, and keeps it up to date. */
export function InventoryView({
  id,
  address,
  canAct = false,
  canCreate = false,
}: InventoryProps) {
  const can = useCan();
  const narrow = useNarrow();
  // The guests whose card shows everything on a phone: there a card starts as two lines.
  const [more, setMore] = useState<ReadonlySet<number>>(new Set());
  const [inventory, setInventory] = useState<Inventory>();
  const [problem, setProblem] = useState("");
  const [jobs, setJobs] = useState<Job[]>([]);
  const [asking, setAsking] = useState<{ guest: Guest; action: Action }>();
  // The guest whose snapshots or backups are shown.
  const [panel, setPanel] = useState<
    { guest: number; kind: PanelKind } | undefined
  >(() => {
    // The address can name a guest and what is open for it, such as /proxmox/1/105/snapshots.
    const path = window.location.pathname;
    const guest = numberAt(path, 1) === id ? numberAt(path, 2) : undefined;
    const kind = parts(path)[3];
    return guest !== undefined &&
      (kind === "snapshots" || kind === "backups" || kind === "resize")
      ? { guest, kind }
      : undefined;
  });
  // The guest that the address named when the page opened. It is marked and brought into view.
  const [named] = useState(() =>
    numberAt(window.location.pathname, 1) === id
      ? numberAt(window.location.pathname, 2)
      : undefined,
  );
  const namedRow = useRef<HTMLTableRowElement>(null);
  const loaded = inventory !== undefined;
  useEffect(() => {
    if (loaded && named !== undefined)
      void namedRow.current?.scrollIntoView?.({ block: "center" });
  }, [loaded, named]);
  // A question or a panel opens above the table, which can be a screen away from the button on a phone.
  const opened = useRef<HTMLDivElement>(null);
  const openedWhat = asking
    ? `ask ${asking.guest.id} ${asking.action}`
    : panel
      ? `${panel.kind} ${panel.guest}`
      : "";
  useEffect(() => {
    if (loaded && openedWhat)
      void opened.current?.scrollIntoView?.({
        block: "start",
        behavior: "smooth",
      });
  }, [loaded, openedWhat]);
  /** Opens or closes the snapshots or backups of a guest, and keeps the address in step. */
  const showPanel = (next?: { guest: number; kind: PanelKind }) => {
    setPanel(next);
    noteAddress(
      next ? `/proxmox/${id}/${next.guest}/${next.kind}` : `/proxmox/${id}`,
    );
  };
  // What each guest's row says about the action that was last asked for from it: the number of
  // the job that is followed, or why the server refused. Kept until dismissed or the next action.
  const [asked, setAsked] = useState<Asked>({});
  const forget = (guest: number) =>
    setAsked((before) =>
      Object.fromEntries(
        Object.entries(before).filter(([key]) => Number(key) !== guest),
      ),
    );
  // Counts up to read the inventory again, after an action has finished.
  const [round, setRound] = useState(0);
  const working = jobs.some((job) => job.state === "running");
  const wasWorking = useRef(false);
  // The search and the filters above the guests.
  // They are kept while the person looks at other pages. A link to one guest shows it whatever was chosen before.
  const tools = useTableTools<"all" | "vm" | "container">(
    "all",
    `guests ${id}`,
    named !== undefined,
  );
  const [status, setStatus] = useRemembered<string>(
    `status guests ${id}`,
    "",
    named !== undefined,
  );
  const [tag, setTag] = useRemembered<string>(
    `tag guests ${id}`,
    "",
    named !== undefined,
  );
  const sort = useSort<Guest>(`guests ${id}`, {
    ID: (guest) => guest.id,
    Name: (guest) => guest.name,
    Type: (guest) => guest.kind,
    Node: (guest) => guest.node,
    Status: (guest) => (guest.template ? "template" : guest.status),
    Processor: (guest) => (guest.status === "running" ? guest.cpu : undefined),
    Memory: (guest) => (guest.status === "running" ? guest.memory : undefined),
    Backup: (guest) =>
      guest.template
        ? undefined
        : backupCover(guest),
  });
  // The address can ask the question before a restart or a shut down, such as /proxmox/1/105/reboot.
  // The quick search leads here. Nothing happens until the person answers.
  const [wanted, setWanted] = useState(() => {
    const action = parts(window.location.pathname)[3];
    return named !== undefined && (action === "reboot" || action === "shutdown")
      ? (action as "reboot" | "shutdown")
      : undefined;
  });
  useEffect(() => {
    if (!inventory || !wanted) return;
    setWanted(undefined);
    const guest = inventory.guests.find((one) => one.id === named);
    if (guest && canAct && can.operate && possible(guest).includes(wanted))
      setAsking({ guest, action: wanted });
    else noteAddress(`/proxmox/${id}/${named}`);
  }, [inventory, wanted, named, canAct, can.operate, id]);
  /** Closes the question. The address no longer asks it, so a reload doesn't bring it back. */
  const closeAsking = () => {
    setAsking(undefined);
    const action = parts(window.location.pathname)[3];
    if (action === "reboot" || action === "shutdown")
      noteAddress(`/proxmox/${id}/${named}`);
  };

  useEffect(() => {
    if (wasWorking.current && !working) setRound((n) => n + 1);
    wasWorking.current = working;
  }, [working]);

  useEffect(() => {
    if (!canAct && !canCreate) return;
    const controller = new AbortController();
    async function load() {
      try {
        const next = await getJobs(id, controller.signal);
        if (!controller.signal.aborted) setJobs(next);
      } catch {
        // The next look tries again.
      }
    }
    void load();
    const timer = working
      ? setInterval(() => void load(), jobsEvery)
      : undefined;
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  }, [id, canAct, canCreate, working]);

  /** Asks for an action. The message of an error is meant for the person. */
  async function order(guest: Guest, action: Action, details?: ActionDetails) {
    const job = await actOnGuest(id, guest.id, action, details);
    setJobs((before) => [job, ...before].slice(0, 10));
    return job;
  }

  /** Asks for a backup to be restored as a new guest. */
  async function restore(
    guest: Guest,
    volume: string,
    newId: number,
    place: string,
  ) {
    forget(guest.id);
    const job = await restoreBackup(id, guest.id, volume, newId, place);
    setJobs((before) => [job, ...before].slice(0, 10));
    setAsked((before) => ({ ...before, [guest.id]: { job: job.id } }));
  }

  async function act(guest: Guest, action: Action) {
    closeAsking();
    forget(guest.id);
    try {
      const job = await order(guest, action);
      setAsked((before) => ({ ...before, [guest.id]: { job: job.id } }));
    } catch (error) {
      const refused = because(powerWords[action]?.failed ?? "That didn't work", (error as Error).message);
      setAsked((before) => ({ ...before, [guest.id]: { refused } }));
    }
  }

  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      if (document.hidden) return; // nobody is looking
      try {
        const next = await getInventory(id, controller.signal);
        if (controller.signal.aborted) return;
        setInventory(next);
        setProblem("");
      } catch (error) {
        if (!controller.signal.aborted) setProblem((error as Error).message);
      }
    }
    void load();
    const timer = setInterval(() => void load(), refreshEvery);
    document.addEventListener("visibilitychange", load);
    return () => {
      controller.abort();
      clearInterval(timer);
      document.removeEventListener("visibilitychange", load);
    };
  }, [id, round]);

  if (!inventory) {
    return problem ? (
      <p className="bad">{problem}</p>
    ) : (
      <p role="status" className="working">Loading inventory…</p>
    );
  }

  const { nodes, guests, storage, backupJobs, backupProblem } = inventory;
  const busy = (guest: Guest) =>
    jobs.some((job) => job.state === "running" && job.guestId === guest.id);
  /** What a guest's row says under its buttons: how the action that was asked for is going, or how it ended. */
  const said = (guest: Guest): OutcomeState | undefined => {
    const mine = asked[guest.id];
    if (mine?.refused) return { state: "failed", text: mine.refused };
    const running = jobs.find(
      (job) => job.state === "running" && job.guestId === guest.id,
    );
    if (running)
      return {
        state: "working",
        text: powerWords[running.action]?.working ?? "Working…",
      };
    const followed = jobs.find((job) => job.id === mine?.job);
    const words = followed && powerWords[followed.action];
    return followed && words ? outcomeOf(followed, words) : undefined;
  };
  /** The same for a guest's open panel, which already says by itself while something runs: only how it ended. */
  const ended = (guest: Guest) => {
    const line = said(guest);
    return line?.state === "working" ? undefined : line;
  };
  // Resizing uses the create token and is for administrators. Everything else here uses the action token.
  const canResize = canCreate && can.admin;
  const shown =
    canAct || canResize
      ? guests.find((guest) => guest.id === panel?.guest)
      : undefined;
  const attention = needsAttention(inventory);
  const real = guests.filter((guest) => !guest.template);
  const statusOf = (guest: Guest) =>
    guest.template ? "template" : guest.status;
  // Every tag that a guest has. A chosen tag that no guest has any more is not a filter.
  const allTags = [
    ...new Set(guests.flatMap((guest) => guest.tags ?? [])),
  ].sort();
  const chosenTag = allTags.includes(tag) ? tag : "";
  const shownGuests = sort.sorted(
    guests.filter(
      (guest) =>
        (tools.view === "all" || guest.kind === tools.view) &&
        (status === "" || statusOf(guest) === status) &&
        (chosenTag === "" || guest.tags?.includes(chosenTag)) &&
        matches(
          tools.words,
          guest.id,
          guest.name,
          guest.node,
          guest.kind === "vm" ? "VM virtual machine" : "Container LXC",
          statusOf(guest),
          guest.hostName,
          ...(guest.tags ?? []),
        ),
    ),
  );
  const clearTools = () => {
    tools.setWords("");
    tools.setView("all");
    setStatus("");
    setTag("");
  };
  const count = (kind: Guest["kind"]) => {
    const all = real.filter((guest) => guest.kind === kind);
    return `${all.filter((guest) => guest.status === "running").length} of ${all.length}`;
  };

  const hostsPart = (
    <>
      <div className="beside">
        <div>
          <Table
            title="Nodes"
            columns={["Node", "Status", "CPU", "Memory", "Uptime"]}
            empty="Proxmox reports no nodes."
          >
            {nodes.map((node) => (
              <tr key={node.name}>
                <th scope="row">
                  {address ? (
                    <a
                      className="outside"
                      href={inProxmox(address, "node", node.name)}
                      target="_blank"
                      rel="noreferrer"
                      title="Open in Proxmox"
                    >
                      {node.name}
                    </a>
                  ) : (
                    node.name
                  )}
                </th>
                <td className={node.online ? "good" : "bad"}>
                  {node.online ? "Online" : "Offline"}
                </td>
                <td>
                  {node.online &&
                    `${formatPart(node.cpu)} of ${cpus(node.cpus)}`}
                </td>
                <td>{node.online && formatUse(node.memory, node.maxMemory)}</td>
                <td>{formatUptime(node.uptime)}</td>
              </tr>
            ))}
          </Table>
        </div>
        <div>
          <Table
            title="Storage"
            columns={["Storage", "Node", "Type", "Status", "In use"]}
            empty="Proxmox reports no storage."
          >
            {storage.map((place) => (
              <tr key={`${place.name} ${place.node}`}>
                <th scope="row">{place.name}</th>
                <td>{place.node || "All nodes"}</td>
                <td>{place.kind}</td>
                <td className={place.active ? "good" : "bad"}>
                  {place.active ? "Available" : "Unavailable"}
                </td>
                <td>{place.active && formatUse(place.used, place.total)}</td>
              </tr>
            ))}
          </Table>
        </div>
      </div>

      <ProxmoxUsage id={id} guests={guests} />
    </>
  );
  const guestsPart = (
    <>
      <div className="opened" ref={opened}>
        {asking && (
          <Question
            key={`${asking.guest.id} ${asking.action}`}
            label="Confirm the action"
            title={`${actionWords[asking.action].button} ${label(asking.guest)}?`}
            warning={actionWords[asking.action].warning}
            yes={`Yes, ${actionWords[asking.action].button.toLowerCase()} ${asking.guest.name || asking.guest.id}`}
            danger={asking.action === "stop"}
            onYes={() => void act(asking.guest, asking.action)}
            onCancel={closeAsking}
          >
            {asking.guest.self && selfWords[asking.action] && (
              <p className="bad">{selfWords[asking.action]}</p>
            )}
          </Question>
        )}
        {shown && canResize && panel?.kind === "resize" && (
          <ResizePanel
            key={shown.id}
            id={id}
            guest={shown}
            busy={busy(shown)}
            onSent={(job) => {
              setJobs((before) =>
                [job, ...before.filter((one) => one.id !== job.id)].slice(
                  0,
                  10,
                ),
              );
              // A change that Proxmox made at once shows in the table straight away.
              if (job.state !== "running") setRound((n) => n + 1);
            }}
            onClose={() => showPanel(undefined)}
          />
        )}
        {shown && canAct && panel?.kind === "snapshots" && (
          <SnapshotsPanel
            key={shown.id}
            id={id}
            guest={shown}
            busy={busy(shown)}
            onOrder={async (action, details) => {
              forget(shown.id);
              const job = await order(shown, action, details);
              setAsked((before) => ({ ...before, [shown.id]: { job: job.id } }));
            }}
            result={<Outcome outcome={ended(shown)} onClose={() => forget(shown.id)} />}
            onClose={() => showPanel(undefined)}
          />
        )}
        {shown && canAct && panel?.kind === "backups" && (
          <BackupsPanel
            key={shown.id}
            id={id}
            guest={shown}
            busy={busy(shown)}
            // Storage that allows backups and that the node of the guest can use.
            storage={storage
              .filter(
                (place) =>
                  place.backups &&
                  place.active &&
                  (place.node === "" || place.node === shown.node),
              )
              .map((place) => place.name)}
            onOrder={async (action, details) => {
              forget(shown.id);
              const job = await order(shown, action, details);
              setAsked((before) => ({ ...before, [shown.id]: { job: job.id } }));
            }}
            result={<Outcome outcome={ended(shown)} onClose={() => forget(shown.id)} />}
            canRestore={canCreate}
            onRestore={(volume, newId, place) =>
              restore(shown, volume, newId, place)
            }
            onClose={() => showPanel(undefined)}
          />
        )}
      </div>

      <Table
        title="Virtual machines and containers"
        className="guests"
        columns={[
          "ID",
          "Name",
          "Type",
          "Node",
          "Status",
          "Processor",
          "Memory",
          "Backup",
          ...(canAct || canResize ? ["Actions"] : []),
        ]}
        empty="There are no virtual machines or containers."
        sort={sort}
        tools={
          <TableTools
            label={
              allTags.length > 0
                ? "Search by name, ID, node or tag"
                : "Search by name, ID or node"
            }
            words={tools.words}
            onWords={tools.setWords}
            viewsLabel="Type"
            views={[
              { name: "all", label: "All", count: guests.length },
              {
                name: "vm",
                label: "VMs",
                count: guests.filter((guest) => guest.kind === "vm").length,
              },
              {
                name: "container",
                label: "Containers",
                count: guests.filter((guest) => guest.kind === "container")
                  .length,
              },
            ]}
            view={tools.view}
            onView={tools.setView}
            shown={shownGuests.length}
            total={guests.length}
            sort={sort}
          >
            <select
              aria-label="Status"
              value={status}
              onChange={(event) => setStatus(event.target.value)}
            >
              <option value="">Any status</option>
              <option value="running">Running</option>
              <option value="stopped">Stopped</option>
              {guests.some((guest) => guest.template) && (
                <option value="template">Templates</option>
              )}
            </select>
            {allTags.length > 0 && (
              <select
                aria-label="Tag"
                value={chosenTag}
                onChange={(event) => setTag(event.target.value)}
              >
                <option value="">Any tag</option>
                {allTags.map((one) => (
                  <option key={one} value={one}>
                    {one}
                  </option>
                ))}
              </select>
            )}
          </TableTools>
        }
        noMatch={
          guests.length > 0 ? (
            <NoMatch
              what="virtual machines or containers"
              onClear={clearTools}
            />
          ) : undefined
        }
      >
        {shownGuests.map((guest) => {
          const running = guest.status === "running";
          return (
            <tr
              key={guest.id}
              ref={guest.id === named ? namedRow : undefined}
              className={
                [
                  guest.id === named ? "target" : "",
                  more.has(guest.id) || panel?.guest === guest.id ? "more" : "",
                ]
                  .join(" ")
                  .trim() || undefined
              }
            >
              <td className="lesser">
                {address ? (
                  <a
                    className="outside"
                    href={inProxmox(address, guest.kind, guest.id)}
                    target="_blank"
                    rel="noreferrer"
                    title="Open in Proxmox"
                    aria-label={`Open ${label(guest)} in Proxmox`}
                  >
                    {guest.id}
                  </a>
                ) : (
                  guest.id
                )}
              </td>
              <th scope="row">
                {guest.name}
                {guest.self && (
                  <span className="note own">IBRAMENU runs here</span>
                )}
                {guest.tags && guest.tags.length > 0 && (
                  <span className="tags">
                    {guest.tags.map((one) => (
                      <button
                        key={one}
                        type="button"
                        className="tag"
                        aria-pressed={chosenTag === one}
                        aria-label={`Tag ${one}`}
                        title={
                          chosenTag === one
                            ? "Show all guests again"
                            : "Show only guests with this tag"
                        }
                        onClick={() => setTag(chosenTag === one ? "" : one)}
                      >
                        {one}
                      </button>
                    ))}
                  </span>
                )}
              </th>
              <td className="lesser">
                {guest.kind === "vm" ? "VM" : "Container"}
                {guest.hostId !== undefined && (
                  <>
                    {", "}
                    <PageLink to={`/linux/${guest.hostId}`}>
                      {guest.hostName === guest.name
                        ? "Linux server"
                        : `Linux server ${guest.hostName}`}
                    </PageLink>
                  </>
                )}
              </td>
              <td className="lesser">{guest.node}</td>
              <td className={running ? "good" : guest.template ? "" : "muted"}>
                {guest.template ? "Template" : capital(guest.status)}
              </td>
              <td>
                {running && `${formatPart(guest.cpu)} of ${cpus(guest.cpus)}`}
              </td>
              <td>{running && formatUse(guest.memory, guest.maxMemory)}</td>
              <td
                className={
                  guest.noBackup && !guest.template ? "bad" : "lesser"
                }
              >
                {!backupProblem && backupCover(guest)}
              </td>
              {(canAct || canResize) && (
                <td>
                  {
                    // The buttons stay while an action runs, switched off: the keyboard keeps its
                    // place on the one that was pressed, and the line under them says how it goes.
                    <span className="actions">
                      {(canAct && can.operate ? possible(guest) : []).map(
                        (action) => (
                          <button
                            key={action}
                            type="button"
                            className={action === "stop" ? "danger" : undefined}
                            aria-label={`${actionWords[action].button} ${guest.name || guest.id}`}
                            aria-disabled={busy(guest)}
                            // Starting harms nothing, so it needs no second click.
                            onClick={() =>
                              busy(guest)
                                ? undefined
                                : action === "start"
                                  ? void act(guest, action)
                                  : setAsking({ guest, action })
                            }
                          >
                            {actionWords[action].button}
                          </button>
                        ),
                      )}
                      {/* Only on a phone, where the card is short until this is pressed. */}
                      <button
                        type="button"
                        className="quiet more-button"
                        aria-expanded={more.has(guest.id)}
                        aria-label={`More about ${guest.name || guest.id}`}
                        onClick={() =>
                          setMore((before) => {
                            const next = new Set(before);
                            if (!next.delete(guest.id)) next.add(guest.id);
                            return next;
                          })
                        }
                      >
                        {more.has(guest.id) ? "Less" : "More"}
                      </button>
                      {!guest.template && guest.status !== "unknown" && (
                        // With Resize there are six buttons, so on a laptop these go on a second line.
                        <span
                          className={
                            canAct && canResize ? "links second" : "links"
                          }
                        >
                          {(
                            [
                              ...(canAct ? ["snapshots", "backups"] : []),
                              ...(canResize ? ["resize"] : []),
                            ] as PanelKind[]
                          ).map((kind) => {
                            const open =
                              panel?.guest === guest.id && panel.kind === kind;
                            return (
                              <button
                                key={kind}
                                type="button"
                                className="quiet"
                                aria-label={
                                  kind === "resize"
                                    ? `Resize ${guest.name || guest.id}`
                                    : `${capital(kind)} of ${guest.name || guest.id}`
                                }
                                aria-expanded={open}
                                onClick={() =>
                                  showPanel(
                                    open
                                      ? undefined
                                      : { guest: guest.id, kind },
                                  )
                                }
                              >
                                {capital(kind)}
                              </button>
                            );
                          })}
                        </span>
                      )}
                    </span>
                  }
                  {/* While the guest's panel is open, the panel says it, once. */}
                  <Outcome
                    outcome={
                      panel?.guest === guest.id ? undefined : said(guest)
                    }
                    onClose={() => forget(guest.id)}
                  />
                </td>
              )}
            </tr>
          );
        })}
      </Table>
    </>
  );

  return (
    <>
      {/* The last inventory stays visible when a refresh fails. */}
      {problem && <p className="bad">This may be out of date. {problem}</p>}
      <dl className="tiles">
        <Tile
          name="Nodes online"
          value={`${nodes.filter((node) => node.online).length} of ${nodes.length}`}
        />
        <Tile name="Virtual machines running" value={count("vm")} />
        <Tile name="Containers running" value={count("container")} />
      </dl>

      <h3>Needs attention</h3>
      {attention.length === 0 ? (
        <p className="muted">Nothing needs attention.</p>
      ) : (
        <ul className="attention">
          {attention.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      )}

      {/* Two short tables share a row where the screen is wide enough. */}
      {narrow ? (
        // On a phone people come for a guest: the guests are first, and the rest is folded under them.
        <>
          {guestsPart}
          <details className="fold">
            <summary>Nodes, storage and graphs</summary>
            {hostsPart}
          </details>
        </>
      ) : (
        <>
          {hostsPart}
          {guestsPart}
        </>
      )}

      {(canAct || canCreate) && jobs.length > 0 && (
        <Table
          title="Latest actions"
          columns={["When", "Action", "Guest", "By", "Result"]}
          empty=""
        >
          {jobs.map((job) => (
            <tr key={job.id}>
              <td>{formatTime(job.startedAt)}</td>
              <td>
                {actionWords[job.action]?.done ?? job.action}
                {job.subject && ` ${job.subject}`}
              </td>
              <th scope="row">
                {job.guestName
                  ? `${job.guestName} (${job.guestId})`
                  : job.guestId || "No guest"}
              </th>
              <td>{job.user}</td>
              <td
                className={
                  job.state === "ok"
                    ? "good"
                    : job.state === "running"
                      ? "wrap"
                      : job.state === "stopped"
                        ? "wrap"
                        : "bad wrap"
                }
              >
                {result(job)}
                <StopJob
                  id={id}
                  job={job}
                  onAsked={(now) =>
                    setJobs((before) =>
                      before.map((one) => (one.id === now.id ? now : one)),
                    )
                  }
                />
              </td>
            </tr>
          ))}
        </Table>
      )}

      {!backupProblem && (
        <Table
          title="Backup jobs"
          columns={["Guests", "Schedule", "Storage", "Status", "Next run"]}
          empty="There are no backup jobs."
        >
          {backupJobs.map((job) => (
            <tr key={job.id}>
              <th scope="row">{job.covers}</th>
              <td>{job.schedule}</td>
              <td>{job.storage}</td>
              <td className={job.enabled ? "" : "muted"}>
                {job.enabled ? "On" : "Off"}
              </td>
              <td>
                {job.enabled && job.nextRun > 0 && formatTime(job.nextRun)}
              </td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

const fullFrom = 0.9; // the part of a storage in use from which it is called nearly full

/** Lists what the person should look at, most serious first. */
function needsAttention({
  nodes,
  guests,
  storage,
  backupProblem,
}: Inventory): string[] {
  const lines: string[] = [];
  for (const node of nodes) {
    if (!node.online) lines.push(`Node ${node.name} is offline.`);
  }
  for (const place of storage) {
    const where = place.node ? ` on ${place.node}` : "";
    if (!place.active) {
      lines.push(`Storage ${place.name}${where} is unavailable.`);
    } else if (place.total > 0 && place.used / place.total >= fullFrom) {
      lines.push(
        `Storage ${place.name}${where} is ${formatPart(Math.min(place.used / place.total, 1))} full.`,
      );
    }
  }
  if (backupProblem) {
    lines.push(backupProblem);
  } else {
    // A template can be made again, so it is not counted.
    const open = guests.filter((guest) => guest.noBackup && !guest.template);
    const list = (some: Guest[]) =>
      some
        .map((guest) =>
          guest.name ? `${guest.name} (${guest.id})` : String(guest.id),
        )
        .join(", ");
    const bare = open.filter((guest) => !guest.backupOff);
    if (bare.length === 1) lines.push(`No backup job covers ${list(bare)}.`);
    if (bare.length > 1)
      lines.push(
        `No backup job covers these ${bare.length} guests: ${list(bare)}.`,
      );
    // A job that is turned off backs nothing up, whatever it lists.
    const off = open.filter((guest) => guest.backupOff);
    const turnOn = "in Proxmox, under Datacenter, Backup.";
    if (off.length === 1)
      lines.push(
        `The only backup job for ${list(off)} is turned off. Turn it on ${turnOn}`,
      );
    if (off.length > 1)
      lines.push(
        `The only backup jobs for these ${off.length} guests are turned off: ${list(off)}. Turn them on ${turnOn}`,
      );
  }
  return lines;
}

/** Says in a few words whether a backup job backs up a guest. */
const backupCover = (guest: Guest) =>
  guest.backupOff
    ? "Backup job is off"
    : guest.noBackup
      ? "No backup job"
      : "In a backup job";

const label = (guest: Guest) =>
  guest.name ? `${guest.name} (${guest.id})` : String(guest.id);

/** The actions that make sense for a guest in its current state. */
function possible(guest: Guest): ("start" | "shutdown" | "reboot" | "stop")[] {
  if (guest.template) return [];
  if (guest.status === "running") return ["shutdown", "reboot", "stop"];
  return guest.status === "stopped" ? ["start"] : [];
}

/** Says how a job ended, in words. */
export function result(job: Job): string {
  switch (job.state) {
    case "running":
      return "Running…";
    case "ok":
      return job.detail ? `Done. ${job.detail}` : "Done";
    case "failed":
      return `Failed: ${job.detail}`;
    case "stopped":
      return job.detail ?? "Stopped.";
    default:
      return `Unknown. ${job.detail}`;
  }
}

const cpus = (count: number) => (count === 1 ? "1 CPU" : `${count} CPUs`);
const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

function Tile({ name, value }: { name: string; value: string }) {
  return (
    <div>
      <dt>{name}</dt>
      <dd>{value}</dd>
    </div>
  );
}

interface TableProps {
  title: string;
  /** For a table that looks its own way on a phone. */
  className?: string;
  columns: string[];
  /** Shown in place of the table when it has no rows. */
  empty: string;
  /** The search box and filters. Shown when the table has rows before filtering. */
  tools?: ReactNode;
  /** Shown in place of the table when the search or a filter leaves no rows. */
  noMatch?: ReactNode;
  /** With it, the headings it names sort the table. */
  sort?: Sort<Guest>;
  children: ReactNode[];
}

function Table({
  title,
  className,
  columns,
  empty,
  tools,
  noMatch,
  sort,
  children,
}: TableProps) {
  return (
    <>
      <h3>{title}</h3>
      {children.length === 0 && !noMatch ? (
        <p className="muted">{empty}</p>
      ) : children.length === 0 ? (
        <>
          {tools}
          {noMatch}
        </>
      ) : (
        <>
          {tools}
          {/* Wide tables scroll sideways on a phone, and the keyboard can reach them. */}
          <div className="scroll" tabIndex={0} role="region" aria-label={title}>
            <table className={className}>
              <thead>
                <tr>
                  {columns.map((column) =>
                    sort ? (
                      <SortHeading key={column} sort={sort} name={column} />
                    ) : (
                      <th key={column} scope="col">
                        {column}
                      </th>
                    ),
                  )}
                </tr>
              </thead>
              <tbody>{children}</tbody>
            </table>
          </div>
        </>
      )}
    </>
  );
}
