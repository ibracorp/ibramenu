import { useCallback, useEffect, useState } from "react";
import {
  addProxmox,
  listProxmox,
  removeProxmox,
  type Connection,
  type ProxmoxAnswer,
  type ProxmoxRequest,
} from "./api";
import { Field, Form } from "./Form";
import { InventoryView } from "./InventoryView";

export function ProxmoxPage() {
  const [connections, setConnections] = useState<Connection[]>();
  const [problem, setProblem] = useState("");

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const list = await listProxmox(signal);
      if (signal?.aborted) return;
      setConnections(list);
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

  return (
    <>
      <h1>Proxmox servers</h1>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!connections && !problem && <p role="status">Loading…</p>}
      {connections?.length === 0 && <p>No Proxmox server is connected yet.</p>}
      {connections && connections.length > 0 && (
        <ul className="cards">
          {connections.map((connection) => (
            <ConnectionCard key={connection.id} connection={connection} onRemoved={load} />
          ))}
        </ul>
      )}
      {connections && <AddProxmox onAdded={load} />}
    </>
  );
}

function ConnectionCard({ connection, onRemoved }: { connection: Connection; onRemoved: () => Promise<void> }) {
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const name = connection.address.replace("https://", "");

  async function remove() {
    try {
      await removeProxmox(connection.id);
      await onRemoved();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <li>
      <div className="row">
        <strong>{name}</strong>
        {!asking && (
          <button type="button" aria-label={`Remove ${name}`} onClick={() => setAsking(true)}>
            Remove
          </button>
        )}
      </div>
      {connection.version ? (
        <p className="good">Connected, Proxmox VE {connection.version}</p>
      ) : (
        <p className="bad">{connection.problem}</p>
      )}
      <p className="muted">Token {connection.tokenId}</p>
      {connection.version && <InventoryView id={connection.id} />}
      {asking && (
        <>
          <p>Remove this server? IBRAMENU forgets the token. Nothing changes on the Proxmox server.</p>
          <div className="row">
            <button type="button" aria-label={`Yes, remove ${name}`} onClick={() => void remove()}>
              Yes, remove
            </button>
            <button type="button" onClick={() => setAsking(false)}>
              Keep
            </button>
          </div>
        </>
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </li>
  );
}

type Confirm = Exclude<ProxmoxAnswer, { state: "connected" }>;

function AddProxmox({ onAdded }: { onAdded: () => Promise<void> }) {
  // The request is kept while the person confirms something about it.
  const [request, setRequest] = useState<ProxmoxRequest>();
  const [confirm, setConfirm] = useState<Confirm>();
  const [formNumber, setFormNumber] = useState(0);

  async function send(next: ProxmoxRequest) {
    const answer = await addProxmox(next);
    if (answer.state === "connected") {
      setConfirm(undefined);
      setRequest(undefined);
      setFormNumber((n) => n + 1); // empties the form
      await onAdded();
    } else {
      setRequest(next);
      setConfirm(answer);
    }
  }

  const cancel = (
    <button type="button" onClick={() => setConfirm(undefined)}>
      Cancel
    </button>
  );

  return (
    <section aria-labelledby="add-heading">
      <h2 id="add-heading">Connect a Proxmox server</h2>

      {confirm?.state === "confirm-certificate" && request && (
        <Form button="Yes, this is my server" onSend={() => send({ ...request, fingerprint: confirm.fingerprint })} extra={cancel}>
          <p>
            <strong>Is this your server?</strong> Proxmox makes its own certificate, which IBRAMENU cannot check by
            itself. Compare this fingerprint with the one that Proxmox shows for <code>pve-ssl.pem</code> under your
            node, System, Certificates.
          </p>
          <p>
            <code className="wrap">{confirm.fingerprint}</code>
          </p>
          <p className="muted">The token is only sent after you confirm, and only to a server with this certificate.</p>
        </Form>
      )}

      {confirm?.state === "confirm-rights" && request && (
        <Form button="Connect anyway" onSend={() => send({ ...request, allowChanges: true })} extra={cancel}>
          <p>
            <strong>This token can do more than read.</strong> IBRAMENU only reads for now, so a read-only token is
            safer if it ever gets into the wrong hands. Beyond reading, it has these rights:
          </p>
          <p>
            <code className="wrap">{confirm.rights.join(", ")}</code>
          </p>
        </Form>
      )}

      {/* Hidden, not removed, so that Cancel brings back what was typed. */}
      <div hidden={!!confirm}>
        <Form
          key={formNumber}
          button="Connect"
          onSend={(values) =>
            send({
              address: String(values.get("address")),
              tokenId: String(values.get("tokenId")),
              secret: String(values.get("secret")),
            })
          }
        >
          <Field
            name="address"
            label="Address"
            hint="For example pve.example.net or 192.0.2.10. Port 8006 is used unless you add another."
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <Field
            name="tokenId"
            label="Token ID"
            hint="For example ibramenu@pve!ibramenu."
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          <Field
            name="secret"
            label="Secret"
            hint="Proxmox shows it once, when you create the token. IBRAMENU saves it encrypted and never shows it again."
            type="password"
            autoComplete="off"
          />
          <details>
            <summary>How do I create a read-only token?</summary>
            <p>Run these commands on the Proxmox server, as root. The last one shows the secret.</p>
            <pre>
              {"pveum user add ibramenu@pve\n" +
                "pveum acl modify / --users ibramenu@pve --roles PVEAuditor\n" +
                "pveum user token add ibramenu@pve ibramenu --privsep 0"}
            </pre>
          </details>
        </Form>
      </div>
    </section>
  );
}
