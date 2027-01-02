import { useRemembered } from "./remember";
import { PageHead } from "./PageHead";
import { useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import {
  confirmBackupServerCertificate,
  getBackupServerCertificate,
  addBackupServer,
  getBackupServerOverview,
  getDatastoreContents,
  listBackupServers,
  removeBackupServer,
  type BackupGroup,
  type BackupServer,
  type BackupServerAnswer,
  type BackupServerOverview,
  type BackupServerRequest,
  type BackupServerTask,
  type BackupSnapshot,
  type Datastore,
  type DatastoreContents,
  type DatastoreJob,
} from "./api";
import { copyText, selectText } from "./copyText";
import { DemoContext, NotInDemo } from "./Demo";
import { useCan } from "./Role";
import { Field, Form, tokenId } from "./Form";
import { NewCertificate } from "./NewCertificate";
import { formatBytes, formatTime, formatUse } from "./format";
import { fewRows, matches, NoMatch, TableTools } from "./TableTools";
import { Question } from "./Question";

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;

export function BackupServerPage() {
  const can = useCan();
  const demo = useContext(DemoContext);
  const [connections, setConnections] = useState<BackupServer[]>();
  const [problem, setProblem] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const list = await listBackupServers(signal);
      if (signal?.aborted) return;
      setConnections(list);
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

  return (
    <>
      <PageHead
        title="Proxmox Backup Server"
        add={can.admin && (demo || connections) ? "Connect a server" : undefined}
        startOpen={connections?.length === 0}
        note={
          <>
            <p className="muted">
              How full your datastores are, whether your backups have been verified, and how the jobs that look after them
              went. IBRAMENU only reads here: it never prunes, deletes or changes a backup.
            </p>
            {connections?.length === 0 && (
              <p className="empty">
                No backup servers connected yet.{!can.admin && " An administrator can connect one."}
              </p>
            )}
          </>
        }
      >
        {demo ? (
          <NotInDemo id="add-backup-server-heading" heading="Connect a backup server">
            Not available in the demo. In your own IBRAMENU, a read-only token is all it takes.
          </NotInDemo>
        ) : (
          connections && <AddBackupServer onAdded={load} />
        )}
      </PageHead>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!connections && !problem && <p role="status" className="working">Loading…</p>}
      {connections && connections.length > 0 && (
        <ul className="cards">
          {connections.map((connection) => (
            <ServerCard key={connection.id} connection={connection} onRemoved={load} />
          ))}
        </ul>
      )}
    </>
  );
}

function ServerCard({ connection, onRemoved }: { connection: BackupServer; onRemoved: () => Promise<void> }) {
  const demo = useContext(DemoContext);
  const can = useCan();
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const name = connection.address.replace("https://", "");

  async function remove() {
    try {
      await removeBackupServer(connection.id);
      await onRemoved();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <li>
      <div className="row">
        <h2 className="plain">{name}</h2>
        {!asking && !demo && can.admin && (
          <button type="button" aria-label={`Remove ${name}`} onClick={() => setAsking(true)}>
            Remove
          </button>
        )}
      </div>
      {connection.version ? (
        <p className="good">Connected, Proxmox Backup Server {connection.version}</p>
      ) : (
        <p className="bad">{connection.problem}</p>
      )}
      {connection.certChanged && can.admin && (
        <NewCertificate
          name={`backup-server-${connection.id}`}
          where="the backup server shows under Dashboard, Show Fingerprint"
          why="A backup server's certificate changes when it is renewed or replaced."
          read={(signal) => getBackupServerCertificate(connection.id, signal)}
          confirm={(fingerprint, password) => confirmBackupServerCertificate(connection.id, fingerprint, password)}
          onDone={onRemoved}
        />
      )}
      <p className="muted">Read-only token {connection.tokenId}</p>
      {connection.version && <ServerView id={connection.id} name={name} />}
      {asking && (
        <Question
          title="Remove this server?"
          warning="IBRAMENU forgets the token. Nothing changes on the backup server."
          yes="Yes, remove"
          yesName={`Yes, remove ${name}`}
          danger
          cancel="Keep"
          onYes={() => void remove()}
          onCancel={() => setAsking(false)}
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

/** How often the page asks a backup server again, in milliseconds. */
const refreshEvery = 60_000;

/** Shows what one backup server holds and how it is doing. */
function ServerView({ id, name }: { id: number; name: string }) {
  const [overview, setOverview] = useState<BackupServerOverview>();
  const [problem, setProblem] = useState("");
  const [asked, setAsked] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    const load = () =>
      getBackupServerOverview(id, controller.signal)
        .then((next) => {
          if (controller.signal.aborted) return;
          setOverview(next);
          setProblem("");
        })
        .catch((error: Error) => {
          if (!controller.signal.aborted) setProblem(error.message);
        });
    void load();
    const timer = window.setInterval(() => void load(), refreshEvery);
    return () => {
      controller.abort();
      window.clearInterval(timer);
    };
  }, [id, asked]);

  if (!overview) return problem ? <p className="bad">{problem}</p> : <p role="status" className="working">Reading the backup server…</p>;

  const attention = overview.findings.filter((finding) => finding.level === "attention");
  return (
    <div className="backup-server">
      {/* The last answer stays visible when a refresh fails. */}
      {problem && <p className="bad">This may be out of date. {problem}</p>}
      <dl className="tiles">
        <div>
          <dt>Datastores</dt>
          <dd>{overview.datastores.length}</dd>
        </div>
        <div>
          <dt>Need attention</dt>
          <dd className={attention.length > 0 ? "bad" : "good"}>{attention.length}</dd>
        </div>
        <div>
          <dt>Tasks failed in 7 days</dt>
          <dd className={overview.failedTasks.length > 0 ? "bad" : undefined}>
            {overview.unread?.includes("tasks") ? "Unknown" : overview.failedTasks.length}
          </dd>
        </div>
      </dl>

      <div className="row">
        <h3 className="grow">Needs attention</h3>
        <button type="button" className="quiet" aria-label={`Refresh ${name}`} onClick={() => setAsked((n) => n + 1)}>
          Refresh
        </button>
      </div>
      {overview.findings.length === 0 ? (
        <p className="muted">Nothing needs attention.</p>
      ) : (
        <ul className="findings">
          {overview.findings.map((finding) => (
            <li key={finding.text} className={finding.level === "attention" ? "bad" : "muted"}>
              {finding.text}
            </li>
          ))}
        </ul>
      )}
      {overview.unread?.includes("jobs") && (
        <p className="muted">
          The token can't read the verification and prune jobs. Give both the user and the token the Audit role on the path / to see them.
        </p>
      )}

      <h3>Datastores</h3>
      {overview.datastores.length === 0 && <p className="muted">This token can't see any datastore.</p>}
      <div className="stores">
        {overview.datastores.map((store) => (
          <DatastorePanel key={store.name} id={id} store={store} jobsRead={!overview.unread?.includes("jobs")} />
        ))}
      </div>

      <h3>Tasks that failed in the last 7 days</h3>
      {overview.unread?.includes("tasks") ? (
        <p className="muted">
          The token can't read the task list. It needs the Sys.Audit privilege, which the Audit role on the path / includes.
        </p>
      ) : overview.failedTasks.length === 0 ? (
        <p className="muted">No tasks failed.</p>
      ) : (
        <Table label={`Tasks that failed on ${name}`} columns={["Ended", "Task", "On", "Started by", "Result"]}>
          {overview.failedTasks.map((task) => (
            <tr key={task.upid}>
              <td>{formatTime(task.endedAt)}</td>
              <td>{taskWords(task)}</td>
              <td>{task.subject?.replaceAll("\\x3a", ":") ?? ""}</td>
              <td>{task.user}</td>
              <td className="bad">{task.status}</td>
            </tr>
          ))}
        </Table>
      )}
    </div>
  );
}

const kindWords: Record<string, string> = {
  backup: "Backup",
  reader: "Restore",
  verificationjob: "Verification job",
  verify: "Verification",
  verify_group: "Verification",
  verify_snapshot: "Verification",
  garbage_collection: "Garbage collection",
  prunejob: "Prune job",
  prune: "Prune",
  syncjob: "Sync job",
  sync: "Sync",
  tape: "Tape backup",
};

/** Names a task in words. A kind that IBRAMENU doesn't know keeps the server's name. */
export const taskWords = (task: Pick<BackupServerTask, "kind">) => kindWords[task.kind] ?? task.kind;

function Table({ label, columns, children }: { label: string; columns: string[]; children: ReactNode }) {
  return (
    // Wide tables scroll sideways on a phone, and the keyboard can reach them.
    <div className="scroll" tabIndex={0} role="region" aria-label={label}>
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
  );
}

/** Writes how far away a time is, such as "in about 5 days". */
export function formatAway(at: number, now: number): string {
  const days = Math.floor((at - now) / 86400);
  if (days < 1) return "in less than a day";
  if (days < 60) return `in about ${plural(days, "day", "days")}`;
  if (days < 730) return `in about ${Math.round(days / 30)} months`;
  return `in about ${Math.round(days / 365)} years`;
}

function DatastorePanel({ id, store, jobsRead }: { id: number; store: Datastore; jobsRead: boolean }) {
  const [open, setOpen] = useState(false);
  const part = store.total > 0 ? Math.min(store.used / store.total, 1) : 0;
  const gc = store.gc;

  return (
    <div className="confirm datastore" role="group" aria-label={`Datastore ${store.name}`}>
      <div className="row">
        <strong>{store.name}</strong>
        {store.comment && <span className="muted grow">{store.comment}</span>}
        {store.maintenance && <span className="muted">Maintenance mode: {store.maintenance}</span>}
      </div>
      {store.problem ? (
        <p className="bad">The server can't read this datastore: {store.problem}</p>
      ) : store.total > 0 ? (
        <>
          <progress className={part >= 0.9 ? "use full" : "use"} max={1} value={part} aria-label={`Space used on ${store.name}`} />
          <p>
            {formatUse(store.used, store.total)} used, {formatBytes(store.available)} free.
            {store.fullAt ? ` At the current rate it will be full ${formatAway(store.fullAt, Date.now() / 1000)}.` : ""}
          </p>
        </>
      ) : (
        <p className="muted">The token can't see how full this datastore is.</p>
      )}

      {gc && (
        <p>
          <strong>Garbage collection</strong>{" "}
          {gc.lastRun ? (
            <>
              last ran {formatTime(gc.lastRun)}
              {gc.lastState && (
                <>
                  : <span className={gc.failed ? "bad" : "good"}>{gc.lastState}</span>
                </>
              )}
              . It freed {formatBytes(gc.removedBytes)}
              {gc.pendingBytes > 0 ? `, and ${formatBytes(gc.pendingBytes)} more will be freed by a later run` : ""}.
            </>
          ) : (
            "has never run, so the space of deleted backups isn't freed."
          )}
          {gc.schedule ? ` Schedule: ${gc.schedule}.` : " No schedule."}
          {gc.nextRun ? ` Next run ${formatTime(gc.nextRun)}.` : ""}
          {gc.diskBytes > 0 && gc.dataBytes > 0 && (
            <>
              {" "}
              Deduplication stores {formatBytes(gc.dataBytes)} of backups in {formatBytes(gc.diskBytes)} (
              {(gc.dataBytes / gc.diskBytes).toFixed(1)} to 1).
            </>
          )}
        </p>
      )}

      {jobsRead && (
        <>
          <Jobs
            title="Verification jobs"
            none="No verification jobs. Without one, a damaged backup is only noticed when you restore it."
            label={`Verification jobs of ${store.name}`}
            jobs={store.verifyJobs}
            detail="Checks again"
            detailOf={(job) => (job.reverifyDays ? `after ${plural(job.reverifyDays, "day", "days")}` : "new backups only")}
          />
          <Jobs
            title="Prune jobs"
            none="No prune jobs. Old backups stay until someone removes them, or until Proxmox VE prunes them after a backup."
            label={`Prune jobs of ${store.name}`}
            jobs={store.pruneJobs}
            detail="Keeps"
            detailOf={(job) => job.keep || "everything"}
          />
        </>
      )}

      <div className="row">
        <button type="button" aria-expanded={open} aria-label={`Show backups in ${store.name}`} onClick={() => setOpen(!open)}>
          {open ? "Hide backups" : "Show backups"}
        </button>
      </div>
      {open && <Contents id={id} store={store.name} />}
    </div>
  );
}

interface JobsProps {
  title: string;
  none: string;
  label: string;
  jobs: DatastoreJob[];
  /** The column that differs between the kinds of job, and what it says for a job. */
  detail: string;
  detailOf: (job: DatastoreJob) => string;
}

function Jobs({ title, none, label, jobs, detail, detailOf }: JobsProps) {
  return (
    <>
      <h4>{title}</h4>
      {jobs.length === 0 ? (
        <p className="muted">{none}</p>
      ) : (
        <Table label={label} columns={["Job", "Schedule", detail, "Last run", "Result", "Next run"]}>
          {jobs.map((job) => (
            <tr key={job.id}>
              <th scope="row">
                {job.id}
                {job.namespace ? ` (namespace ${job.namespace})` : ""}
                {job.comment && <span className="muted"> {job.comment}</span>}
              </th>
              <td>{job.disabled ? "Turned off" : job.schedule || "Not scheduled"}</td>
              <td>{detailOf(job)}</td>
              <td>{job.lastRun ? formatTime(job.lastRun) : "Never"}</td>
              <td className={job.lastState ? (job.failed ? "bad" : "good") : "muted"}>{job.lastState || "Not run yet"}</td>
              <td>{job.nextRun && !job.disabled ? formatTime(job.nextRun) : ""}</td>
            </tr>
          ))}
        </Table>
      )}
    </>
  );
}

const kindOf: Record<BackupGroup["kind"], string> = { vm: "VM", ct: "Container", host: "Computer" };

/** Says in a few words how the backups of a group were verified, and how good that is. */
export function verificationOf(group: Pick<BackupGroup, "count" | "verified" | "failed" | "unverified">): [words: string, look: string] {
  if (group.failed > 0) return [`${group.failed} failed`, "bad"];
  if (group.unverified === 0) return ["All verified", "good"];
  if (group.verified === 0) return ["Never verified", "muted"];
  return [`${group.verified} of ${group.count} verified`, "muted"];
}

/** Lists the backups of one datastore. It is only read when a person asks, because that takes a large server a while. */
function Contents({ id, store }: { id: number; store: string }) {
  const [contents, setContents] = useState<DatastoreContents>();
  const [problem, setProblem] = useState("");
  const [shown, setShown] = useState<string>();
  const [words, setWords] = useRemembered<string>(`words backups ${id} ${store}`, "");

  useEffect(() => {
    const controller = new AbortController();
    getDatastoreContents(id, store, controller.signal)
      .then((next) => {
        if (!controller.signal.aborted) setContents(next);
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, [id, store]);

  if (problem) return <p className="bad">{problem}</p>;
  if (!contents) return <p role="status" className="working">Reading the backups. On a large datastore this takes a moment…</p>;
  if (contents.groups.length === 0) return <p className="muted">This datastore has no backups that the token can see.</p>;

  const namespaces = contents.groups.some((group) => group.namespace);
  const key = (group: BackupGroup) => `${group.namespace ?? ""}/${group.kind}/${group.id}`;
  const groups = contents.groups.filter((group) =>
    matches(words, `${kindOf[group.kind] ?? group.kind} ${group.id}`, group.note, group.namespace, verificationOf(group)[0]),
  );
  return (
    <>
      <p>
        {plural(contents.snapshots, "backup", "backups")} of {plural(contents.groups.length, "guest or computer", "guests and computers")}:{" "}
        {contents.verified} verified,{" "}
        <span className={contents.failed > 0 ? "bad" : undefined}>{contents.failed} failed verification</span>, {contents.unverified} never
        verified.
      </p>
      {contents.skipped && contents.skipped.length > 0 && (
        <p className="muted">Not shown, because the token can't read them: the namespaces {contents.skipped.join(", ")}.</p>
      )}
      {contents.groups.length > fewRows && (
        <TableTools label="Search by guest, ID or note" words={words} onWords={setWords} shown={groups.length} total={contents.groups.length} />
      )}
      {groups.length === 0 && <NoMatch what="backups" onClear={() => setWords("")} />}
      {groups.length > 0 && (
      <Table
        label={`Backups in ${store}`}
        columns={["Backup of", ...(namespaces ? ["Namespace"] : []), "Backups", "Latest", "Size", "Verification", ""]}
      >
        {groups.map((group) => {
          const [words, look] = verificationOf(group);
          const label = `${kindOf[group.kind] ?? group.kind} ${group.id}`;
          const open = shown === key(group);
          return (
            <GroupRows key={key(group)} group={group} columns={namespaces ? 7 : 6} open={open} label={label}>
              <th scope="row">
                {label}
                {group.note && <span className="muted"> {group.note}</span>}
              </th>
              {namespaces && <td>{group.namespace ?? ""}</td>}
              <td>{group.count}</td>
              <td>{formatTime(group.lastBackup)}</td>
              <td>{group.snapshots[0]?.size ? formatBytes(group.snapshots[0].size) : ""}</td>
              <td className={look}>{words}</td>
              <td className="actions">
                <button
                  type="button"
                  aria-expanded={open}
                  aria-label={`Details of the backups of ${label}${group.namespace ? ` in ${group.namespace}` : ""}`}
                  onClick={() => setShown(open ? undefined : key(group))}
                >
                  Details
                </button>
              </td>
            </GroupRows>
          );
        })}
      </Table>
      )}
    </>
  );
}

interface GroupRowsProps {
  group: BackupGroup;
  columns: number;
  open: boolean;
  label: string;
  children: ReactNode;
}

function GroupRows({ group, columns, open, label, children }: GroupRowsProps) {
  return (
    <>
      <tr>{children}</tr>
      {open && (
        <tr>
          <td colSpan={columns}>
            <div className="confirm" role="group" aria-label={`Backups of ${label}`}>
              {group.owner && <p className="muted">Owned by {group.owner} on the backup server.</p>}
              <ul className="plain">
                {group.snapshots.map((snapshot) => (
                  <li key={snapshot.time}>
                    {formatTime(snapshot.time)}
                    {snapshot.size ? `, ${formatBytes(snapshot.size)}` : ""}: <Verification snapshot={snapshot} />
                    {snapshot.protected && ", protected from pruning"}
                    {snapshot.encrypted && ", encrypted"}
                    {snapshot.note && <span className="muted"> {snapshot.note}</span>}
                  </li>
                ))}
              </ul>
              {group.count > group.snapshots.length && (
                <p className="muted">
                  The newest {group.snapshots.length} of {group.count} backups are shown.
                </p>
              )}
            </div>
          </td>
        </tr>
      )}
    </>
  );
}

function Verification({ snapshot }: { snapshot: BackupSnapshot }) {
  if (!snapshot.verify) return <span className="muted">never verified</span>;
  const when = snapshot.verifiedAt ? ` ${formatTime(snapshot.verifiedAt)}` : "";
  return snapshot.verify === "ok" ? (
    <span className="good">verified{when}</span>
  ) : (
    <span className="bad">verification failed{when}</span>
  );
}

type Confirm = Exclude<BackupServerAnswer, { state: "connected" }>;

/** The commands that create a read-only user and token on a backup server. The third one prints the secret. */
export const tokenCommands =
  "proxmox-backup-manager user create ibramenu@pbs\n" +
  "proxmox-backup-manager acl update / Audit --auth-id ibramenu@pbs\n" +
  "proxmox-backup-manager user generate-token ibramenu@pbs ibramenu\n" +
  "proxmox-backup-manager acl update / Audit --auth-id 'ibramenu@pbs!ibramenu'";

function AddBackupServer({ onAdded }: { onAdded: () => Promise<void> }) {
  // The request is kept while the person confirms something about it.
  const [request, setRequest] = useState<BackupServerRequest>();
  const [confirm, setConfirm] = useState<Confirm>();
  const [formNumber, setFormNumber] = useState(0);
  const [copied, setCopied] = useState<"yes" | "no">();
  const commands = useRef<HTMLPreElement>(null);

  async function send(next: BackupServerRequest) {
    const answer = await addBackupServer(next);
    if (answer.state === "connected") {
      setConfirm(undefined);
      setRequest(undefined);
      setFormNumber((n) => n + 1); // empties the form
      await onAdded();
    } else {
      setRequest(next);
      setConfirm(answer);
    }
  }

  async function copy() {
    if (await copyText(tokenCommands)) {
      setCopied("yes");
      return;
    }
    // The browser did not allow it: mark the commands, so one key press copies them.
    selectText(commands.current);
    setCopied("no");
  }

  const cancel = (
    <button type="button" onClick={() => setConfirm(undefined)}>
      Cancel
    </button>
  );

  return (
    <section aria-labelledby="add-backup-server-heading">
      <h2 id="add-backup-server-heading">Connect a backup server</h2>

      {confirm?.state === "confirm-certificate" && request && (
        <Form button="Yes, this is my server" onSend={() => send({ ...request, fingerprint: confirm.fingerprint })} extra={cancel}>
          <p>
            <strong>Is this your server?</strong> Its certificate is self-signed, so compare this fingerprint with the one the backup server shows under Dashboard, Show Fingerprint.
          </p>
          <p>
            <code className="wrap">{confirm.fingerprint}</code>
          </p>
          <p className="muted">The token is only sent after you confirm, and only to a server with this certificate.</p>
        </Form>
      )}

      {confirm?.state === "confirm-rights" && request && (
        <Form button="Connect anyway" onSend={() => send({ ...request, allowMore: true })} extra={cancel}>
          <p>
            <strong>This token can do more than read.</strong> IBRAMENU only reads from a backup server, so a read-only token is safer if it ever leaks. Beyond the Audit privileges, it has:
          </p>
          <p>
            <code className="wrap">{confirm.rights.join(", ")}</code>
          </p>
        </Form>
      )}

      {/* Hidden, not removed, so that Cancel brings back what was typed. */}
      <div hidden={!!confirm}>
        <p>
          IBRAMENU reads your backup server with a token that can only look. Create one with the four commands below, in the backup
          server's shell as root, then enter it here.
        </p>
        <pre ref={commands}>{tokenCommands}</pre>
        <div className="row">
          <button type="button" onClick={() => void copy()}>
            {copied === "yes" ? "Copied" : "Copy the commands"}
          </button>
          <span className="bad" aria-live="polite">
            {copied === "no" && "Copy blocked by the browser. The commands are selected: press Ctrl+C (Cmd+C on a Mac)."}
          </span>
        </div>
        <p className="muted">
          The third command prints the token: <code>tokenid</code> is the token ID and <code>value</code> is the secret, shown only once. The Audit role is read-only. Both the user and the token need it.
        </p>
        <Form
          key={formNumber}
          button="Connect"
          onSend={(values) =>
            send({
              address: String(values.get("pbsAddress")),
              tokenId: String(values.get("pbsTokenId")),
              secret: String(values.get("pbsSecret")),
            })
          }
        >
          <Field
            name="pbsAddress"
            label="Address"
            hint="For example pbs.example.net or 192.0.2.20. Port 8007 is used unless you specify another."
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <Field
            name="pbsTokenId"
            label="Token ID"
            hint="For example ibramenu@pbs!ibramenu."
            check={tokenId("ibramenu@pbs!ibramenu")}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <Field
            name="pbsSecret"
            label="Secret"
            hint="IBRAMENU saves it encrypted and never shows it again."
            type="password"
            autoComplete="off"
          />
        </Form>
      </div>
    </section>
  );
}
