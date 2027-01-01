import { useRef, useState } from "react";
import { getDiagnostics } from "./api";
import { copyText, selectText } from "./copyText";
import { useCan } from "./Role";

const docs = "https://github.com/ibracorp/ibramenu/blob/v3/platform/docs";
export const troubleshootingGuide = `${docs}/troubleshooting.md#when-something-goes-wrong`;
const limitsGuide = `${docs}/limits.md#what-it-does-not-do-yet`;
const issues = "https://github.com/ibracorp/ibramenu/issues/new";
/** Where each kind of feedback goes. The forms are in .github/ISSUE_TEMPLATE. */
export const feedback = {
  problem: `${issues}?template=1-bug-version-3.yml`,
  idea: `${issues}?template=3-idea.yml`,
  app: `${issues}?template=4-app-request.yml`,
  security: "https://github.com/ibracorp/ibramenu/security/advisories/new",
  discord: "https://discord.gg/VWAG7rZ",
};

function Outside({ to, children }: { to: string; children: string }) {
  return (
    <a href={to} target="_blank" rel="noreferrer">
      {children}
    </a>
  );
}

/** Where to turn when something doesn't work, and how to tell the project about it. */
export function HelpPage({ version = "" }: { version?: string }) {
  const can = useCan();
  return (
    <>
      <h1>Help</h1>
      <div className="sections">
        <section>
          <h2>When something goes wrong</h2>
          <p>The guide lists the common problems and how to fix each one.</p>
          <ul className="plain">
            <li>
              <Outside to={troubleshootingGuide}>When something goes wrong</Outside>
            </li>
            <li>
              <Outside to={limitsGuide}>What it does not do yet</Outside>
            </li>
          </ul>
        </section>
        <section>
          <h2>Feedback</h2>
          <p>Each link opens a short form on GitHub. Questions are quickest on Discord.</p>
          <ul className="plain">
            <li>
              <Outside to={feedback.problem}>Report a problem</Outside>
            </li>
            <li>
              <Outside to={feedback.idea}>Suggest an idea</Outside>
            </li>
            <li>
              <Outside to={feedback.app}>Request an app</Outside>
            </li>
            <li>
              <Outside to={feedback.discord}>Ask on Discord</Outside>
            </li>
            <li>
              <Outside to={feedback.security}>Report a security problem privately</Outside>
            </li>
          </ul>
          {version && <p className="muted">You're on IBRAMENU {version}.</p>}
        </section>
        {can.admin ? (
          <DiagnosticsSection />
        ) : (
          <section>
            <h2>Diagnostics file</h2>
            <p className="muted">The diagnostics file is for administrators.</p>
          </section>
        )}
      </div>
    </>
  );
}

/** Today's date in the file's name, so that two files can be told apart. */
const fileName = (at: Date) => `ibramenu-diagnostics-${at.toISOString().slice(0, 10)}.json`;

/**
 * Shows the diagnostics file, and saves or copies exactly the text that is
 * shown. The person reads it before it leaves their browser.
 */
function DiagnosticsSection() {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const [copied, setCopied] = useState<"" | "yes" | "no">("");
  const shown = useRef<HTMLPreElement>(null);

  async function show() {
    setBusy(true);
    setProblem("");
    setCopied("");
    try {
      setText(JSON.stringify(await getDiagnostics(), null, 2));
    } catch (error) {
      setProblem((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  function download() {
    const address = URL.createObjectURL(new Blob([text + "\n"], { type: "application/json" }));
    const link = document.createElement("a");
    link.href = address;
    link.download = fileName(new Date());
    document.body.append(link);
    link.click();
    link.remove();
    // The browser has taken the file by then.
    setTimeout(() => URL.revokeObjectURL(address), 60_000);
  }

  async function copy() {
    if (await copyText(text)) {
      setCopied("yes");
      return;
    }
    selectText(shown.current);
    setCopied("no");
  }

  return (
    <section className="diagnostics">
      <h2>Diagnostics file</h2>
      <p>
        Versions, counts and states to attach to a problem report. It has no names, addresses, tokens, passwords or
        logs, and nothing is sent anywhere: you see the whole file here first.
      </p>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {busy && <p role="status" className="working">Asking your servers for their versions…</p>}
      {text ? (
        <>
          <pre className="script" ref={shown} tabIndex={0} role="region" aria-label="The diagnostics file">
            {text}
          </pre>
          <div className="row">
            <button type="button" className="main" onClick={download}>
              Download
            </button>
            <button type="button" onClick={() => void copy()}>
              {copied === "yes" ? "Copied" : "Copy"}
            </button>
            <button type="button" className="quiet" disabled={busy} onClick={() => void show()}>
              Refresh
            </button>
          </div>
          {copied === "no" && (
            <p role="alert" className="bad">
              Couldn't copy. The text is selected: press Ctrl+C, or Cmd+C on a Mac.
            </p>
          )}
        </>
      ) : (
        <button type="button" className="main" disabled={busy} onClick={() => void show()}>
          Show the file
        </button>
      )}
    </section>
  );
}
