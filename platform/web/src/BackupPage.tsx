import { useEffect, useState } from "react";
import { downloadBackup, getAccount, getBackupInfo, Problem, restoreInstallation, serverIsUp, type Restoring } from "./api";
import { Field, Form } from "./Form";
import { formatTime } from "./format";
import { PageLink } from "./PageLink";
import { useCan } from "./Role";

/** Backs up everything IBRAMENU keeps into one file, and restores such a file. */
export function BackupPage() {
  const [ready, setReady] = useState<{ available: boolean; twoFactor: boolean }>();
  const [problem, setProblem] = useState("");
  const [restoring, setRestoring] = useState<Restoring>();
  const can = useCan();

  useEffect(() => {
    if (!can.admin) return;
    const controller = new AbortController();
    Promise.all([getBackupInfo(controller.signal), getAccount(controller.signal)])
      .then(([info, account]) => {
        if (!controller.signal.aborted) setReady({ available: info.available, twoFactor: account.twoFactor });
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
        <p role="status">Loading…</p>
      ) : !ready.available ? (
        <p className="empty">Backups aren't available here.</p>
      ) : (
        <>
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
        <Field name="backup-repeat" label="Confirm backup password" type="password" autoComplete="new-password" />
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
      <p role="status">Restoring {what}. IBRAMENU is restarting…</p>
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
