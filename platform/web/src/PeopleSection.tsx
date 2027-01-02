import { useCallback, useEffect, useState } from "react";
import { addPerson, listPeople, Problem, removePerson, resetPerson, setPersonRole, type Person } from "./api";
import { Field, Form, sameAs } from "./Form";
import { formatTime } from "./format";
import { roleWords, type Role } from "./Role";
import { Question } from "./Question";

const roles: Role[] = ["viewer", "operator", "admin"];

/** What each role may do, in the words of the page. */
export const roleHints: Record<Role, string> = {
  viewer: "Sees everything, changes nothing.",
  operator:
    "Also starts, stops and restarts guests, containers and services, takes snapshots and backups, installs updates, updates apps and runs schedules.",
  admin: "Also creates, deletes and restores, installs apps, connects servers, changes schedules and alerts, and manages people.",
};

type Asking = { what: "add" } | { what: "role" | "password" | "remove"; person: Person };

function RoleChoice({ name, role }: { name: string; role?: Role }) {
  return (
    <fieldset>
      <legend>Role</legend>
      {roles.map((one) => (
        <label className="choice" key={one}>
          <input type="radio" name={name} value={one} defaultChecked={one === (role ?? "viewer")} />{" "}
          <span>
            <strong>{roleWords[one]}</strong> <span className="muted">{roleHints[one]}</span>
          </span>
        </label>
      ))}
    </fieldset>
  );
}

/** The fields that prove once more who is changing the accounts. */
function Proof({ twoFactor }: { twoFactor: boolean }) {
  return (
    <>
      <Field
        name="people-your-password"
        label="Confirm with your password"
        hint="Your own password, so that an open browser isn't enough to change who has access."
        type="password"
        autoComplete="current-password"
      />
      {twoFactor && (
        <Field
          name="people-your-code"
          label="Your two-factor code"
          hint="From your authenticator app, or a recovery code. Each code works once, so wait for the next one before another change."
          autoComplete="one-time-code"
        />
      )}
    </>
  );
}

function newPassword(values: FormData): string {
  const next = String(values.get("people-new-password"));
  if (next !== values.get("people-repeat-password")) throw new Problem("The two passwords don't match.");
  return next;
}

const newPasswordFields = (
  <>
    <Field
      name="people-new-password"
      label="Password for them"
      hint="At least 12 characters. Pass it on in person or over a channel you trust, and ask them to change it on their Account page."
      type="password"
      autoComplete="new-password"
      minLength={12}
      maxLength={256}
    />
    <Field
      name="people-repeat-password"
      label="Confirm their password"
      type="password"
      autoComplete="new-password"
      check={sameAs("people-new-password", "The two passwords don't match.")}
    />
  </>
);

/** Lets an administrator decide who has an account and what each person may do. */
export function PeopleSection({ me }: { me: string }) {
  const [people, setPeople] = useState<Person[]>();
  const [problem, setProblem] = useState("");
  const [asking, setAsking] = useState<Asking>();
  const [done, setDone] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const list = await listPeople(signal);
      if (signal?.aborted) return;
      setPeople(list);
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

  function ask(next: Asking | undefined) {
    setAsking(next);
    setDone("");
  }

  async function finish(message: string) {
    setAsking(undefined);
    setDone(message);
    await load();
  }

  const cancel = (
    <button type="button" onClick={() => ask(undefined)}>
      Cancel
    </button>
  );
  const password = (values: FormData) => String(values.get("people-your-password"));
  const code = (values: FormData) => String(values.get("people-your-code") ?? "");
  const isMe = (person: Person) => person.name.toLowerCase() === me.toLowerCase();
  // The server asks for a code if the administrator uses them.
  const yourPassword = <Proof twoFactor={people?.find(isMe)?.twoFactor ?? false} />;

  return (
    <section className="people" aria-labelledby="people-heading">
      <div className="row section-head">
        <h2 id="people-heading">People</h2>
        {people && !asking && (
          <button type="button" onClick={() => ask({ what: "add" })}>
            Add a person
          </button>
        )}
      </div>
      <p>
        Give each person their own account, with only the access they need. The Activity page shows who did what.
      </p>
      {asking?.what === "add" && (
        <Form
          button="Add person"
          extra={cancel}
          onSend={async (values) => {
            const name = String(values.get("people-name")).trim();
            await addPerson(name, String(values.get("people-role")) as Role, newPassword(values), password(values), code(values));
            await finish(`${name} can sign in now.`);
          }}
        >
          <h3>Add a person</h3>
          <Field name="people-name" label="Name" hint="What they sign in with." autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={64} />
          <RoleChoice name="people-role" />
          {newPasswordFields}
          {yourPassword}
        </Form>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!people && !problem && <p role="status" className="working">Loading…</p>}
      {people && (
        <div className="scroll" tabIndex={0} role="region" aria-label="List of people">
          <table>
            <thead>
              <tr>
                {["Name", "Role", "Two-factor codes", "Added", "Actions"].map((column) => (
                  <th key={column} scope="col">
                    {column}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {people.map((person) => (
                <tr key={person.id}>
                  <th scope="row">
                    {person.name}
                    {isMe(person) && <span className="muted"> (you)</span>}
                  </th>
                  <td>{roleWords[person.role]}</td>
                  <td className={person.twoFactor ? "good" : "muted"}>{person.twoFactor ? "On" : "Off"}</td>
                  <td>{formatTime(person.createdAt)}</td>
                  <td>
                    {!isMe(person) && (
                      <span className="actions">
                        <button type="button" aria-label={`Change the role of ${person.name}`} onClick={() => ask({ what: "role", person })}>
                          Change role
                        </button>
                        <button type="button" aria-label={`Reset the password of ${person.name}`} onClick={() => ask({ what: "password", person })}>
                          Reset password
                        </button>
                        <button type="button" className="quiet" aria-label={`Remove ${person.name}`} onClick={() => ask({ what: "remove", person })}>
                          Remove
                        </button>
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {done && <p role="status">{done}</p>}
      {asking?.what === "role" && (
        <Form
          key={`role ${asking.person.id}`}
          button="Save role"
          extra={cancel}
          onSend={async (values) => {
            const role = String(values.get("people-role")) as Role;
            await setPersonRole(asking.person.id, role, password(values), code(values));
            await finish(`${asking.person.name} is now ${role === "viewer" ? "a viewer" : role === "operator" ? "an operator" : "an administrator"}.`);
          }}
        >
          <h3>Change the role of {asking.person.name}</h3>
          <p className="muted">The new role applies straight away, also where they're signed in now.</p>
          <RoleChoice name="people-role" role={asking.person.role} />
          {yourPassword}
        </Form>
      )}
      {asking?.what === "password" && (
        <Form
          key={`password ${asking.person.id}`}
          button="Reset password"
          extra={cancel}
          onSend={async (values) => {
            await resetPerson(asking.person.id, newPassword(values), password(values), code(values));
            await finish(`${asking.person.name} has a new password and has been signed out everywhere.`);
          }}
        >
          <h3>Reset the password of {asking.person.name}</h3>
          <p>
            For someone who forgot their password or lost their phone. They're signed out everywhere
            {asking.person.twoFactor ? ", and their two-factor codes are turned off until they set them up again" : ""}.
          </p>
          {newPasswordFields}
          {yourPassword}
        </Form>
      )}
      {asking?.what === "remove" && (
        <Question
          key={`remove ${asking.person.id}`}
          title={`Remove ${asking.person.name}?`}
          warning="They're signed out and can't sign in any more. What they did stays on the Activity page."
          yes={`Yes, remove ${asking.person.name}`}
          danger
          onYes={async (values) => {
            await removePerson(asking.person.id, password(values), code(values));
            await finish(`${asking.person.name} has been removed.`);
          }}
          onCancel={() => ask(undefined)}
        >
          {yourPassword}
        </Question>
      )}
    </section>
  );
}
