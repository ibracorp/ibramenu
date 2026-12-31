import { useState } from "react";
import { signIn, type DemoAccount, type Session } from "./api";
import { Entrance } from "./Brand";
import { Field, Form } from "./Form";

interface Props {
  onDone: (session: Session) => void;
  /** The account to sign in with, when this IBRAMENU is a demo. */
  demo?: DemoAccount;
  /** True when a page was open and the session ended. A number: after that many minutes without the person doing anything. */
  ended?: boolean | number;
}

export function SignInPage({ onDone, demo, ended }: Props) {
  // Filled in when the password was right and a two-factor code is asked next.
  // It is only kept until the code is sent with it.
  const [checked, setChecked] = useState<{ name: string; password: string }>();

  async function send(name: string, password: string, code?: string) {
    const answer = await signIn(name, password, code);
    if (answer.state === "code-needed") setChecked({ name, password });
    else onDone(answer);
  }

  if (checked) {
    return (
      <Entrance>
        <h1>Enter your code</h1>
        <Form
          button="Sign in"
          onSend={(values) => send(checked.name, checked.password, String(values.get("code")))}
          extra={
            <button type="button" onClick={() => setChecked(undefined)}>
              Back
            </button>
          }
        >
          <Field
            name="code"
            label="Code from your authenticator app"
            autoComplete="one-time-code"
            autoCapitalize="characters"
            spellCheck={false}
            autoFocus
          />
        </Form>
        <p className="muted">
          Don't have your phone? Enter one of your recovery codes instead. If you have neither, run{" "}
          <code>ibramenu reset-password</code> on the server. That also turns two-factor codes off.
        </p>
      </Entrance>
    );
  }
  return (
    <Entrance>
      <h1>Sign in to IBRAMENU</h1>
      {ended && (
        <p role="status">
          {typeof ended === "number"
            ? `You were signed out after ${ended === 1 ? "a minute" : `${ended} minutes`} without activity.`
            : "You've been signed out."}{" "}
          Sign in again to pick up where you left off.
        </p>
      )}
      <Form button="Sign in" onSend={(values) => send(String(values.get("name")), String(values.get("password")))}>
        <Field
          name="name"
          label="Name"
          autoComplete="username"
          autoCapitalize="none"
          autoFocus
          defaultValue={demo?.name}
        />
        <Field
          name="password"
          label="Password"
          type="password"
          autoComplete="current-password"
          defaultValue={demo?.password}
        />
      </Form>
      {demo ? (
        <p className="muted">
          This is a demo with made-up servers. The name is <code>{demo.name}</code> and the password is{" "}
          <code>{demo.password}</code>, and both are already filled in.
        </p>
      ) : (
        <p className="muted">
          Forgot your password? Run <code>ibramenu reset-password</code> on the server.
        </p>
      )}
    </Entrance>
  );
}
