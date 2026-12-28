import { useState } from "react";
import { changePassword, Problem } from "./api";
import { Field, Form } from "./Form";

/** Lets the person who is signed in look after their own sign-in. */
export function AccountPage() {
  return (
    <>
      <h1>Account</h1>
      <PasswordSection />
    </>
  );
}

function PasswordSection() {
  // Counts the changes, so that the form starts empty again after each one.
  const [changes, setChanges] = useState(0);

  async function send(values: FormData) {
    const next = String(values.get("new-password"));
    if (next !== values.get("repeat-password")) {
      throw new Problem("The two new passwords are not the same.");
    }
    await changePassword(String(values.get("current-password")), next);
    setChanges((count) => count + 1);
  }

  return (
    <section>
      <h2>Password</h2>
      {changes > 0 && (
        <p role="status">Your password is changed. You are signed out everywhere else.</p>
      )}
      <Form key={changes} button="Change password" onSend={send}>
        <Field name="current-password" label="Current password" type="password" autoComplete="current-password" />
        <Field
          name="new-password"
          label="New password"
          hint="At least 12 characters."
          type="password"
          autoComplete="new-password"
          minLength={12}
          maxLength={256}
        />
        <Field name="repeat-password" label="New password again" type="password" autoComplete="new-password" />
      </Form>
    </section>
  );
}
