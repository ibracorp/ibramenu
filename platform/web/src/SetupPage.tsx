import { useState } from "react";
import { Problem, restoreInstallation, setUp, type Restoring, type Session } from "./api";
import { Restarting } from "./BackupPage";
import { Entrance } from "./Brand";
import { Field, Form, sameAs } from "./Form";

export function SetupPage({ onDone }: { onDone: (session: Session) => void }) {
  async function send(values: FormData) {
    const password = String(values.get("password"));
    if (password !== values.get("repeat")) {
      throw new Problem("The two passwords don't match.");
    }
    onDone(await setUp(String(values.get("code")), String(values.get("name")), password));
  }

  const [restoring, setRestoring] = useState<Restoring>();
  const [fromBackup, setFromBackup] = useState(false);

  const [file, setFile] = useState<File>();

  async function restore(values: FormData) {
    if (!file || file.size === 0) {
      throw new Problem("Choose a backup file first.");
    }
    setRestoring(
      await restoreInstallation(file, String(values.get("restore-backup-password")), { setupCode: String(values.get("restore-code")) }),
    );
  }

  if (restoring) {
    return (
      <Entrance>
        <h1>Restore IBRAMENU</h1>
        <Restarting restoring={restoring} />
      </Entrance>
    );
  }
  if (fromBackup) {
    return (
      <Entrance>
        <h1>Restore IBRAMENU</h1>
        <p>
          Restoring a backup file from another IBRAMENU brings back its account, server connections, schedules and
          history. IBRAMENU then restarts, and you sign in with the account from the backup.
        </p>
        <Form
          button="Restore and restart"
          onSend={restore}
          extra={
            <button type="button" onClick={() => {
                setFromBackup(false);
                setFile(undefined);
              }}>
              Cancel
            </button>
          }
        >
          <Field
            name="restore-code"
            label="Setup code"
            hint="You'll find it in the server's log, after “setup code”. It proves this server is yours."
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            autoFocus
          />
          <Field name="restore-file" label="Backup file" type="file" accept=".ibramenu" onChange={(event) => setFile(event.target.files?.[0])} />
          <Field
            name="restore-backup-password"
            label="Backup password"
            hint="The one chosen when the backup was downloaded."
            type="password"
            autoComplete="off"
          />
        </Form>
      </Entrance>
    );
  }
  return (
    <Entrance>
      <h1>Set up IBRAMENU</h1>
      <p>Create the administrator account. You only do this once.</p>
      <Form
        button="Create account"
        onSend={send}
        extra={
          <button type="button" className="quiet" onClick={() => setFromBackup(true)}>
            Restore from a backup instead
          </button>
        }
      >
        <Field
          name="code"
          label="Setup code"
          hint="You'll find it in the server's log, after “setup code”. It proves this server is yours."
          autoComplete="off"
          autoCapitalize="characters"
          spellCheck={false}
          autoFocus
        />
        <Field name="name" label="Name" autoComplete="username" autoCapitalize="none" maxLength={64} />
        <Field
          name="password"
          label="Password"
          hint="At least 12 characters."
          type="password"
          autoComplete="new-password"
          minLength={12}
          maxLength={256}
        />
        <Field name="repeat" label="Confirm password" type="password" autoComplete="new-password" check={sameAs("password", "The two passwords don't match.")} />
      </Form>
    </Entrance>
  );
}
