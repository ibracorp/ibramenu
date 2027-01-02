import { useEffect, useState } from "react";
import {
  backUpNow,
  downloadBackup,
  getAccount,
  getBackupInfo,
  Problem,
  restoreInstallation,
  saveBackupPlan,
  savedBackupAddress,
  serverIsUp,
  type Restoring,
  type ScheduledBackups,
} from "./api";
import { Field, Form, sameAs, ZoneField } from "./Form";
import { formatBytes, formatTime } from "./format";
import { dayOrder, daysText, dayWords } from "./MaintenancePage";
import { PageLink } from "./PageLink";
import { useCan } from "./Role";

/** Backs up everything IBRAMENU keeps into one file, and restores such a file. */
export function BackupPage() {
  const [ready, setReady] = useState<{ available: boolean; twoFactor: boolean; scheduled?: ScheduledBackups }>();
  const [problem, setProblem] = useState("");
  const [restoring, setRestoring] = useState<Restoring>();
  const can = useCan();

  useEffect(() => {
    if (!can.admin) return;
    const controller = new AbortController();
    Promise.all([getBackupInfo(controller.signal), getAccount(controller.signal)])
      .then(([info, account]) => {
        if (!controller.signal.aborted) setReady({ available: info.available, twoFactor: account.twoFactor, scheduled: info.scheduled });
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, [can.admin]);

  if (!can.admin) {
    return (
      <>
        <h1>Backup</h1>
        <p className="empty">Backing up and restoring IBRAMENU is for administrators.</p>
      </>
    );
  }
  if (restoring) {
    return (
      <>
        <h1>Backup</h1>
        <Restarting restoring={restoring} />
      </>
    );
  }
  return (
    <>
      <h1>Backup</h1>
      <p>
        <PageLink to="/account">Back to Account</PageLink>
      </p>
      {problem ? (
        <p role="alert" className="bad">
          {problem}
        </p>
      ) : !ready ? (
        <p role="status" className="working">Loading…</p>
      ) : !ready.available ? (
        <p className="empty">Backups aren't available here.</p>
      ) : (
        <>
          {ready.scheduled && (
            <ScheduledSection
              scheduled={ready.scheduled}
              twoFactor={ready.twoFactor}
              onChange={(scheduled) => setReady({ ...ready, scheduled })}
            />
          )}
          <DownloadSection twoFactor={ready.twoFactor} />
          <RestoreSection twoFactor={ready.twoFactor} onDone={setRestoring} />
        </>
      )}
    </>
  );
}

/** The fields that prove once more who is asking. */
function Proof({ prefix, twoFactor, current }: { prefix: string; twoFactor: boolean; current?: boolean }) {
  // Before a restore, "current" tells this password from the one in the backup.
  return (
    <>
      <Field
        name={`${prefix}-password`}
        label={current ? "Your current IBRAMENU password" : "Your IBRAMENU password"}
        type="password"
        autoComplete="current-password"
      />
      {twoFactor && (
        <Field
          name={`${prefix}-code`}
          label={current ? "Your current two-factor code" : "Two-factor code"}
          hint="From your authenticator app, or a recovery code."
          autoComplete="one-time-code"
        />
      )}
    </>
  );
}

/** Writes the size of a backup, which is often far less than a MiB. */
const formatSize = (bytes: number) =>
  bytes < 2 ** 20
    ? `${Math.max(1, Math.round(bytes / 1024))} KiB`
    : formatBytes(bytes);

const guide =
  "https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/backup.md#keep-a-copy-somewhere-else";

/** IBRAMENU backs itself up to a folder on chosen days, and keeps the newest few. */
function ScheduledSection({
  scheduled,
  twoFactor,
  onChange,
}: {
  scheduled: ScheduledBackups;
  twoFactor: boolean;
  onChange: (scheduled: ScheduledBackups) => void;
}) {
  // Open until a plan has been saved once.
  const [editing, setEditing] = useState(!scheduled.hasPassword);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [enabled, setEnabled] = useState(
    scheduled.hasPassword ? scheduled.enabled : true,
  );
  const [days, setDays] = useState(scheduled.days);
  const { last } = scheduled;

  async function runNow() {
    if (busy) return;
    setBusy(true);
    setProblem("");
    try {
      const info = await backUpNow();
      if (info.scheduled) onChange(info.scheduled);
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function send(values: FormData) {
    const passphrase = String(values.get("scheduled-backup-password") ?? "");
    if (passphrase !== String(values.get("scheduled-backup-repeat") ?? "")) {
      throw new Problem("The two backup passwords don't match.");
    }
    const info = await saveBackupPlan(
      {
        enabled,
        days,
        time: String(values.get("scheduled-time")),
        zone: String(values.get("scheduled-zone")).trim(),
        keep: Number(values.get("scheduled-keep")),
      },
      {
        password: String(values.get("scheduled-password")),
        code: String(values.get("scheduled-code") ?? ""),
      },
      passphrase,
    );
    if (info.scheduled) onChange(info.scheduled);
    setEditing(false);
  }

  return (
    <section className="scheduled-backups">
      <div className="row section-head">
        <h2>Scheduled backups</h2>
        {scheduled.hasPassword && !editing && (
          <>
            <button
              type="button"
              aria-disabled={busy}
              onClick={() => void runNow()}
            >
              {busy ? "Backing up…" : "Back up now"}
            </button>
            <button type="button" onClick={() => setEditing(true)}>
              Change
            </button>
          </>
        )}
      </div>
      {!scheduled.hasPassword ? (
        <p>
          IBRAMENU can save a backup of itself on the days you choose and keep
          the newest few.
        </p>
      ) : (
        <p className="notes">
          {scheduled.enabled ? (
            <span className="note good">
              {daysText(scheduled.days)} at {scheduled.time} ({scheduled.zone})
            </span>
          ) : (
            <span className="note">Off</span>
          )}
          <span className="note">Keeps {scheduled.keep}</span>
          {scheduled.nextDue ? (
            <span className="note">Next: {formatTime(scheduled.nextDue)}</span>
          ) : null}
          {last?.ok && (
            <span className="note good">
              Last backup: {formatTime(last.at)}
              {last.checked ? ", read back and checked" : ""}
            </span>
          )}
          {scheduled.overdue && <span className="note bad">Overdue</span>}
          {last && !last.ok && (
            <span className="note bad">
              Last backup failed: {formatTime(last.at)}
            </span>
          )}
        </p>
      )}
      {last && !last.ok && (
        <p role="alert" className="bad">
          The last backup wasn't saved. {last.detail}
          {last.retryAt ? ` IBRAMENU will try again at ${new Date(last.retryAt * 1000).toLocaleTimeString(undefined, { timeStyle: "short" })}.` : ""}
        </p>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      <p className={scheduled.sameDisk ? "elsewhere same" : "elsewhere"}>
        {scheduled.sameDisk ? (
          <>
            <strong>These backups are on the same disk as IBRAMENU.</strong> If
            this machine or its disk is lost, they are lost with it. Download
            one now and then and keep it somewhere else, or{" "}
            <a href={guide} target="_blank" rel="noreferrer">
              save them to another disk or a network share
            </a>
            .
          </>
        ) : (
          <>
            These backups are on a different disk or share than IBRAMENU's data.
            They only help if that disk isn't in the same machine.
          </>
        )}{" "}
        Folder: <code>{scheduled.folder}</code>
      </p>
      {editing && (
        <div className="adding">
          <Form
            button={scheduled.hasPassword ? "Save" : "Save and turn on"}
            onSend={send}
            extra={
              scheduled.hasPassword && (
                <button type="button" onClick={() => setEditing(false)}>
                  Cancel
                </button>
              )
            }
          >
            {scheduled.hasPassword && (
              <label className="choice">
                <input
                  type="checkbox"
                  checked={enabled}
                  onChange={(event) => setEnabled(event.target.checked)}
                />{" "}
                Back up on a schedule
              </label>
            )}
            <div
              className="field"
              role="group"
              aria-labelledby="scheduled-days"
            >
              <label id="scheduled-days">Days</label>
              <div className="row">
                {dayOrder.map((day) => (
                  <label key={day}>
                    <input
                      type="checkbox"
                      checked={days.includes(day)}
                      onChange={(event) =>
                        setDays(
                          event.target.checked
                            ? [...days, day]
                            : days.filter((other) => other !== day),
                        )
                      }
                    />{" "}
                    {dayWords[day]}
                  </label>
                ))}
              </div>
            </div>
            <Field
              name="scheduled-time"
              label="Time of day"
              type="time"
              className="short"
              defaultValue={scheduled.time}
            />
            <ZoneField name="scheduled-zone" value={scheduled.zone} />
            <Field
              name="scheduled-keep"
              label="Backups to keep"
              hint="Older ones are deleted after each new backup."
              type="number"
              className="short"
              min={1}
              max={60}
              defaultValue={scheduled.keep}
            />
            <Field
              name="scheduled-backup-password"
              label={
                scheduled.hasPassword
                  ? "New password for scheduled backups"
                  : "Password for scheduled backups"
              }
              hint={
                scheduled.hasPassword
                  ? "Leave empty to keep the saved one. Backups already saved keep the password they were made with."
                  : "At least 12 characters. Every scheduled backup is encrypted with it, and you'll need it to restore one. Keep it in a password manager."
              }
              type="password"
              autoComplete="new-password"
              minLength={12}
              maxLength={256}
              required={!scheduled.hasPassword}
            />
            <Field
              name="scheduled-backup-repeat"
              label="Confirm that password"
              type="password"
              autoComplete="new-password"
              required={!scheduled.hasPassword}
              check={sameAs("scheduled-backup-password", "The two backup passwords don't match.")}
            />
            <Proof prefix="scheduled" twoFactor={twoFactor} />
          </Form>
        </div>
      )}
      {scheduled.copies.length > 0 && (
        <div
          className="scroll"
          tabIndex={0}
          role="region"
          aria-label="Saved backups"
        >
          <table>
            <thead>
              <tr>
                <th scope="col">Saved backup</th>
                  <th scope="col">Size</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {scheduled.copies.map((copy) => (
                <tr key={copy.name}>
                  <th scope="row" title={copy.name}>{formatTime(copy.at)}</th>
                  <td>{formatSize(copy.size)}</td>
                  <td>
                    <a
                      href={savedBackupAddress(copy.name)}
                      download={copy.name}
                      aria-label={`Download ${copy.name}`}
                    >
                      Download
                    </a>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function DownloadSection({ twoFactor }: { twoFactor: boolean }) {
  // Counts the downloads, so that the form starts empty again after each one.
  const [downloads, setDownloads] = useState(0);
  const [name, setName] = useState("");

  async function send(values: FormData) {
    const passphrase = String(values.get("backup-password"));
    if (passphrase !== values.get("backup-repeat")) {
      throw new Problem("The two backup passwords don't match.");
    }
    const backup = await downloadBackup(String(values.get("download-password")), String(values.get("download-code") ?? ""), passphrase);
    save(backup.name, backup.file);
    setName(backup.name);
    setDownloads((count) => count + 1);
  }

  return (
    <section>
      <h2>Download a backup</h2>
      <p>
        One file with everything IBRAMENU keeps: your account, the connections to your Proxmox and Linux servers with
        their saved tokens, schedules, the activity history and the HTTPS certificate IBRAMENU made. It doesn't
        include your guests, your apps or their data.
      </p>
      <p>
        The file is encrypted with a backup password you choose here. Anyone who has both the file and that password
        can reach your connected servers, so keep them apart, and keep the password in a password manager. Without
        the password the file can't be opened, not even by you.
      </p>
      {downloads > 0 && (
        <p role="status" className="good">
          Downloaded {name}. Keep it somewhere other than this server.
        </p>
      )}
      <Form key={downloads} button="Download backup" onSend={send}>
        <Field
          name="backup-password"
          label="Backup password"
          hint="At least 12 characters. You'll need it to restore this file."
          type="password"
          autoComplete="new-password"
          minLength={12}
          maxLength={256}
        />
        <Field
          name="backup-repeat"
          label="Confirm backup password"
          type="password"
          autoComplete="new-password"
          check={sameAs("backup-password", "The two backup passwords don't match.")}
        />
        <Proof prefix="download" twoFactor={twoFactor} />
      </Form>
    </section>
  );
}

function RestoreSection({ twoFactor, onDone }: { twoFactor: boolean; onDone: (restoring: Restoring) => void }) {
  const [file, setFile] = useState<File>();

  async function send(values: FormData) {
    if (!file || file.size === 0) {
      throw new Problem("Choose a backup file first.");
    }
    if (!values.get("restore-sure")) {
      throw new Problem("Tick the box to say that this IBRAMENU may be replaced with the backup.");
    }
    onDone(
      await restoreInstallation(file, String(values.get("restore-backup-password")), {
        password: String(values.get("restore-password")),
        code: String(values.get("restore-code") ?? ""),
      }),
    );
  }

  return (
    <section>
      <h2>Restore from a backup</h2>
      <p>
        Restoring replaces everything in this IBRAMENU with what's in the backup: the account and its password,
        two-factor codes, server connections, schedules and history. Anything added since the backup was made is no
        longer shown, and Linux servers added since then have to be added again. Your servers themselves aren't
        touched.
      </p>
      <p>
        IBRAMENU checks the file first and changes nothing if it can't be used. Then it restarts, which takes a few
        seconds, and you sign in with the account from the backup. The data from before the restore is kept on the
        server in the folder <code>before-restore</code> of the data folder, until the next restore.
      </p>
      <Form button="Restore and restart" onSend={send}>
        <Field name="restore-file" label="Backup file" type="file" accept=".ibramenu" onChange={(event) => setFile(event.target.files?.[0])} />
        <Field
          name="restore-backup-password"
          label="Password of that backup"
          hint="The one chosen when the backup was downloaded."
          type="password"
          autoComplete="off"
        />
        <Proof prefix="restore" twoFactor={twoFactor} current />
        <label className="choice">
          <input type="checkbox" name="restore-sure" required /> Replace everything in this IBRAMENU with the backup
        </label>
      </Form>
    </section>
  );
}

/** Hands a file to the browser to save. */
function save(name: string, file: Blob) {
  const address = URL.createObjectURL(file);
  const link = document.createElement("a");
  link.href = address;
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  // The browser has taken the file by then.
  setTimeout(() => URL.revokeObjectURL(address), 60_000);
}

/** Shown while IBRAMENU restarts with the restored data, and after. */
export function Restarting({ restoring }: { restoring: Restoring }) {
  const [state, setState] = useState<"restarting" | "slow" | "back">("restarting");

  useEffect(() => {
    let tries = 0;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    async function ask() {
      tries++;
      // The first answers may still come from the server that is stopping.
      if (tries > 2 && (await serverIsUp())) {
        if (!stopped) setState("back");
        return;
      }
      if (stopped) return;
      if (tries > 20) setState("slow");
      timer = setTimeout(() => void ask(), 1500);
    }
    timer = setTimeout(() => void ask(), 1500);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, []);

  const what = `the backup from ${formatTime(restoring.created)}${restoring.version ? ` (IBRAMENU ${restoring.version})` : ""}`;
  if (state === "back") {
    return (
      <>
        <p className="good">Restored {what}. Sign in with the account from the backup.</p>
        <div className="row">
          <button type="button" className="main" onClick={() => window.location.assign("/")}>
            Go to sign-in
          </button>
        </div>
      </>
    );
  }
  return (
    <>
      <p role="status" className="working">Restoring {what}. IBRAMENU is restarting…</p>
      {state === "slow" && (
        <p className="muted">
          This is taking longer than usual. Reload the page: your browser may ask you to accept the certificate that
          came with the backup. If IBRAMENU doesn't come back, start it again on the server; the restore carries on
          from where it was.
        </p>
      )}
    </>
  );
}
