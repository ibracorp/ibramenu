import { signIn, type Session } from "./api";
import { Entrance } from "./Brand";
import { Field, Form } from "./Form";

export function SignInPage({ onDone }: { onDone: (session: Session) => void }) {
  return (
    <Entrance>
      <h1>Sign in to IBRAMENU</h1>
      <Form
        button="Sign in"
        onSend={async (values) => onDone(await signIn(String(values.get("name")), String(values.get("password"))))}
      >
        <Field name="name" label="Name" autoComplete="username" autoCapitalize="none" autoFocus />
        <Field name="password" label="Password" type="password" autoComplete="current-password" />
      </Form>
      <p className="muted">
        Forgot your password? Run <code>ibramenu reset-password</code> on the server.
      </p>
    </Entrance>
  );
}
