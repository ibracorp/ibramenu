import { useEffect, useMemo, useState } from "react";
import { encode } from "uqr";
import {
  changePassword,
  getAccount,
  newRecoveryCodes,
  Problem,
  startTwoFactor,
  turnOffTwoFactor,
  turnOnTwoFactor,
  type Account,
  type TwoFactorSetup,
} from "./api";
import { Field, Form, sameAs } from "./Form";
import { PageLink } from "./PageLink";
import { PeopleSection, roleHints } from "./PeopleSection";
import { roleWords, useCan } from "./Role";
import { TakeTheTour } from "./Tour";

/** Lets the person who is signed in look after their own sign-in. */
export function AccountPage({ name = "" }: { name?: string }) {
  const can = useCan();
  return (
    <>
      <h1>Account</h1>
      <div className="sections">
        <PasswordSection />
        <TwoFactorSection />
        <div>
          <section>
            <h2>Your role</h2>
            <p>
              <strong>{roleWords[can.role]}.</strong> {roleHints[can.role]}
              {!can.admin && " To do more, ask an administrator to change your role."}
            </p>
          </section>
          {can.admin && (
            <section>
              <h2>Backup and restore</h2>
              <p>
                Save everything IBRAMENU keeps into one encrypted file, or bring this IBRAMENU back from such a file.{" "}
                <PageLink to="/backup">Back up or restore IBRAMENU</PageLink>
              </p>
            </section>
          )}
          <TakeTheTour />
        </div>
      </div>
      {can.admin && <PeopleSection me={name} />}
    </>
  );
}

function PasswordSection() {
  // Counts the changes, so that the form starts empty again after each one.
  const [changes, setChanges] = useState(0);

  async function send(values: FormData) {
    const next = String(values.get("new-password"));
    if (next !== values.get("repeat-password")) {
      throw new Problem("The two new passwords don't match.");
    }
    await changePassword(String(values.get("current-password")), next);
    setChanges((count) => count + 1);
  }

  return (
    <section>
      <h2>Password</h2>
      {changes > 0 && <p role="status">Your password has been changed. You've been signed out everywhere else.</p>}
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
        <Field
          name="repeat-password"
          label="Confirm new password"
          type="password"
          autoComplete="new-password"
          check={sameAs("new-password", "The two new passwords don't match.")}
        />
      </Form>
    </section>
  );
}

function TwoFactorSection() {
  const [account, setAccount] = useState<Account>();
  const [problem, setProblem] = useState("");
  const [setup, setSetup] = useState<TwoFactorSetup>();
  // Recovery codes are only known right after they are made.
  const [codes, setCodes] = useState<string[]>();
  const [notice, setNotice] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    getAccount(controller.signal)
      .then((answer) => {
        if (!controller.signal.aborted) setAccount(answer);
      })
      .catch((error: Error) => {
        if (!controller.signal.aborted) setProblem(error.message);
      });
    return () => controller.abort();
  }, []);

  function show(recoveryCodes: string[]) {
    setSetup(undefined);
    setNotice("");
    setCodes(recoveryCodes);
    setAccount({ twoFactor: true, recoveryCodesLeft: recoveryCodes.length });
  }

  let body;
  if (!account) {
    body = problem ? (
      <p role="alert" className="bad">
        {problem}
      </p>
    ) : (
      <p role="status" className="working">Loading…</p>
    );
  } else if (codes) {
    body = <RecoveryCodes codes={codes} onDone={() => setCodes(undefined)} />;
  } else if (setup) {
    body = (
      <>
        <p>
          Scan this with an authenticator app, such as Aegis, 2FAS, Google Authenticator or the one in your password
          manager. Then enter the code the app shows. Nothing changes until you do.
        </p>
        <QRCode text={setup.uri} />
        <p>
          Can't scan it? Enter this key in the app instead: <code className="wrap">{groups(setup.secret)}</code>
        </p>
        <Form
          button="Turn on"
          onSend={async (values) => show(await turnOnTwoFactor(String(values.get("first-code"))))}
          extra={
            <button type="button" onClick={() => setSetup(undefined)}>
              Cancel
            </button>
          }
        >
          <Field name="first-code" label="Code from the app" autoComplete="one-time-code" inputMode="numeric" />
        </Form>
      </>
    );
  } else if (!account.twoFactor) {
    body = (
      <>
        <p>
          Two-factor codes are off. With them on, signing in needs your password and a code from an app on your
          phone, so a stolen password isn't enough on its own.
        </p>
        <Form
          button="Set up two-factor codes"
          onSend={async (values) => {
            setNotice("");
            setSetup(await startTwoFactor(String(values.get("setup-password"))));
          }}
        >
          <Field name="setup-password" label="Your password" type="password" autoComplete="current-password" />
        </Form>
      </>
    );
  } else {
    body = (
      <>
        <p>
          Two-factor codes are on. {left(account.recoveryCodesLeft)}
          {account.recoveryCodesLeft <= 3 && " Generate new ones before they run out."}
        </p>
        <details>
          <summary>Generate new recovery codes</summary>
          <p>The old ones stop working.</p>
          <Form
            button="Generate new recovery codes"
            onSend={async (values) =>
              show(await newRecoveryCodes(String(values.get("codes-password")), String(values.get("codes-code"))))
            }
          >
            <Field name="codes-password" label="Your password" type="password" autoComplete="current-password" />
            <Field name="codes-code" label="Code from the app" autoComplete="one-time-code" spellCheck={false} />
          </Form>
        </details>
        <details>
          <summary>Turn off two-factor codes</summary>
          <p>If you lost your phone, enter a recovery code instead of a code from the app.</p>
          <Form
            button="Turn off two-factor codes"
            onSend={async (values) => {
              await turnOffTwoFactor(String(values.get("off-password")), String(values.get("off-code")));
              setAccount({ twoFactor: false, recoveryCodesLeft: 0 });
              setNotice("Two-factor codes are off. You can remove IBRAMENU from your authenticator app.");
            }}
          >
            <Field name="off-password" label="Your password" type="password" autoComplete="current-password" />
            <Field name="off-code" label="Code from the app" autoComplete="one-time-code" spellCheck={false} />
          </Form>
        </details>
      </>
    );
  }

  return (
    <section>
      <h2>Two-factor codes</h2>
      {notice && <p role="status">{notice}</p>}
      {body}
    </section>
  );
}

function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  return (
    <>
      <p role="status">
        <strong>Two-factor codes are on. Save these recovery codes now.</strong> They won't be shown again.
      </p>
      <p>
        Each one signs you in once without your phone. Keep them separate from your password, for example on paper. You've been signed out everywhere else.
      </p>
      <pre aria-label="Recovery codes">{codes.join("\n")}</pre>
      <div className="row">
        <button type="button" className="main" onClick={onDone}>
          I have saved them
        </button>
      </div>
    </>
  );
}

const left = (count: number) =>
  count === 0
    ? "You have no recovery codes left."
    : count === 1
      ? "You have 1 recovery code left."
      : `You have ${count} recovery codes left.`;

/** Splits a key into groups of four, which are easier to type. */
const groups = (key: string) => key.replace(/(.{4})(?=.)/g, "$1 ");

/** Draws a QR code. It is always dark on white, because cameras expect that. */
function QRCode({ text }: { text: string }) {
  const { size, path } = useMemo(() => {
    const code = encode(text, { border: 2 });
    let path = "";
    code.data.forEach((row, y) =>
      row.forEach((dark, x) => {
        if (dark) path += `M${x} ${y}h1v1h-1z`;
      }),
    );
    return { size: code.size, path };
  }, [text]);
  return (
    <svg className="qr" viewBox={`0 0 ${size} ${size}`} role="img" aria-label="QR code for your authenticator app">
      <rect width={size} height={size} fill="#fff" />
      <path d={path} fill="#000" />
    </svg>
  );
}
