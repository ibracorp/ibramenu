import { useEffect, useState, type ReactNode } from "react";
import { getInventory, type Guest, type Inventory } from "./api";
import { formatPart, formatTime, formatUptime, formatUse } from "./format";

const refreshEvery = 30_000; // milliseconds

/** Shows what one Proxmox server holds, and keeps it up to date. */
export function InventoryView({ id }: { id: number }) {
  const [inventory, setInventory] = useState<Inventory>();
  const [problem, setProblem] = useState("");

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
  }, [id]);

  if (!inventory) {
    return problem ? <p className="bad">{problem}</p> : <p role="status">Reading the inventory…</p>;
  }

  const { nodes, guests, storage, backupJobs, backupProblem } = inventory;
  const attention = needsAttention(inventory);
  const real = guests.filter((guest) => !guest.template);
  const count = (kind: Guest["kind"]) => {
    const all = real.filter((guest) => guest.kind === kind);
    return `${all.filter((guest) => guest.status === "running").length} of ${all.length}`;
  };

  return (
    <>
      {/* The last inventory stays visible when a refresh fails. */}
      {problem && <p className="bad">This may be out of date. {problem}</p>}
      <dl className="tiles">
        <Tile name="Nodes online" value={`${nodes.filter((node) => node.online).length} of ${nodes.length}`} />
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

      <Table title="Nodes" columns={["Node", "Status", "Processor", "Memory", "Running for"]} empty="Proxmox reports no nodes.">
        {nodes.map((node) => (
          <tr key={node.name}>
            <th scope="row">{node.name}</th>
            <td className={node.online ? "good" : "bad"}>{node.online ? "Online" : "Offline"}</td>
            <td>{node.online && `${formatPart(node.cpu)} of ${cpus(node.cpus)}`}</td>
            <td>{node.online && formatUse(node.memory, node.maxMemory)}</td>
            <td>{formatUptime(node.uptime)}</td>
          </tr>
        ))}
      </Table>

      <Table
        title="Virtual machines and containers"
        columns={["ID", "Name", "Type", "Node", "Status", "Processor", "Memory", "Backup"]}
        empty="There are no virtual machines or containers."
      >
        {guests.map((guest) => {
          const running = guest.status === "running";
          return (
            <tr key={guest.id}>
              <td>{guest.id}</td>
              <th scope="row">{guest.name}</th>
              <td>{guest.kind === "vm" ? "Virtual machine" : "Container"}</td>
              <td>{guest.node}</td>
              <td className={running ? "good" : guest.template ? "" : "muted"}>
                {guest.template ? "Template" : capital(guest.status)}
              </td>
              <td>{running && `${formatPart(guest.cpu)} of ${cpus(guest.cpus)}`}</td>
              <td>{running && formatUse(guest.memory, guest.maxMemory)}</td>
              <td className={guest.noBackup && !guest.template ? "bad" : ""}>
                {!backupProblem && (guest.noBackup ? "No backup job" : "In a backup job")}
              </td>
            </tr>
          );
        })}
      </Table>

      <Table title="Storage" columns={["Storage", "Node", "Type", "Status", "In use"]} empty="Proxmox reports no storage.">
        {storage.map((place) => (
          <tr key={`${place.name} ${place.node}`}>
            <th scope="row">{place.name}</th>
            <td>{place.node || "All nodes"}</td>
            <td>{place.kind}</td>
            <td className={place.active ? "good" : "bad"}>{place.active ? "Available" : "Not available"}</td>
            <td>{place.active && formatUse(place.used, place.total)}</td>
          </tr>
        ))}
      </Table>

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
              <td className={job.enabled ? "" : "muted"}>{job.enabled ? "On" : "Turned off"}</td>
              <td>{job.enabled && job.nextRun > 0 && formatTime(job.nextRun)}</td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

const fullFrom = 0.9; // the part of a storage in use from which it is called nearly full

/** Lists what the person should look at, most serious first. */
function needsAttention({ nodes, guests, storage, backupProblem }: Inventory): string[] {
  const lines: string[] = [];
  for (const node of nodes) {
    if (!node.online) lines.push(`Node ${node.name} is offline.`);
  }
  for (const place of storage) {
    const where = place.node ? ` on ${place.node}` : "";
    if (!place.active) {
      lines.push(`Storage ${place.name}${where} is not available.`);
    } else if (place.total > 0 && place.used / place.total >= fullFrom) {
      lines.push(`Storage ${place.name}${where} is ${formatPart(Math.min(place.used / place.total, 1))} full.`);
    }
  }
  if (backupProblem) {
    lines.push(backupProblem);
  } else {
    // A template can be made again, so it is not counted.
    const bare = guests.filter((guest) => guest.noBackup && !guest.template);
    const names = bare.map((guest) => (guest.name ? `${guest.name} (${guest.id})` : String(guest.id))).join(", ");
    if (bare.length === 1) lines.push(`No backup job covers ${names}.`);
    if (bare.length > 1) lines.push(`No backup job covers these ${bare.length} guests: ${names}.`);
  }
  return lines;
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
  columns: string[];
  /** Shown in place of the table when it has no rows. */
  empty: string;
  children: ReactNode[];
}

function Table({ title, columns, empty, children }: TableProps) {
  return (
    <>
      <h3>{title}</h3>
      {children.length === 0 ? (
        <p className="muted">{empty}</p>
      ) : (
        // Wide tables scroll sideways on a phone, and the keyboard can reach them.
        <div className="scroll" tabIndex={0} role="region" aria-label={title}>
          <table>
            <thead>
              <tr>
                {columns.map((column) => (
                  <th key={column} scope="col">
                    {column}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>{children}</tbody>
          </table>
        </div>
      )}
    </>
  );
}
