import { Problem, setUp, type Session } from "./api";
import { Entrance } from "./Brand";
import { Field, Form } from "./Form";

export function SetupPage({ onDone }: { onDone: (session: Session) => void }) {
  async function send(values: FormData) {
    const password = String(values.get("password"));
    if (password !== values.get("repeat")) {
      throw new Problem("The two passwords don't match.");
    }
    onDone(await setUp(String(values.get("code")), String(values.get("name")), password));
  }

  return (
    <Entrance>
      <h1>Set up IBRAMENU</h1>
      <p>Create the administrator account. You only do this once.</p>
      <Form button="Create account" onSend={send}>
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
        <Field name="repeat" label="Confirm password" type="password" autoComplete="new-password" />
      </Form>
    </Entrance>
  );
}
