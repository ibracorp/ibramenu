import { useState } from "react";
import { signIn, type Session } from "./api";
import { Entrance } from "./Brand";
import { Field, Form } from "./Form";

export function SignInPage({ onDone }: { onDone: (session: Session) => void }) {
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
      <Form button="Sign in" onSend={(values) => send(String(values.get("name")), String(values.get("password")))}>
        <Field name="name" label="Name" autoComplete="username" autoCapitalize="none" autoFocus />
        <Field name="password" label="Password" type="password" autoComplete="current-password" />
      </Form>
      <p className="muted">
        Forgot your password? Run <code>ibramenu reset-password</code> on the server.
      </p>
    </Entrance>
  );
}
