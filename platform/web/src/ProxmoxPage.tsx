import { PageHead } from "./PageHead";
import { useCallback, useContext, useEffect, useState } from "react";
import { numberAt, useArrival } from "./address";
import { useCan } from "./Role";
import { DemoContext, NotInDemo } from "./Demo";
import {
  confirmProxmoxCertificate,
  getProxmoxCertificate,
  addProxmox,
  listProxmox,
  removeActionToken,
  removeProxmox,
  saveSetupCode,
  setActionToken,
  type Connection,
  type LevelResult,
  type ProxmoxAnswer,
  type ProxmoxRequest,
} from "./api";
import { Field, Form, tokenId } from "./Form";
import { NewCertificate } from "./NewCertificate";
import { InventoryView } from "./InventoryView";
import { LevelProblems, SetupCommand } from "./ProxmoxSetup";
import { Question } from "./Question";

export function ProxmoxPage() {
  const demo = useContext(DemoContext);
  const can = useCan();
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
      <PageHead
        title="Proxmox servers"
        add={can.admin && (demo || connections) ? "Connect a server" : undefined}
        startOpen={connections?.length === 0}
        note={
          connections?.length === 0 && (
            <p className="empty">
              No Proxmox servers connected yet.{!can.admin && " An administrator can connect one."}
            </p>
          )
        }
      >
        {demo ? (
          <NotInDemo id="add-heading" heading="Connect a Proxmox server">
            Not available in the demo. In your own IBRAMENU, one command on the Proxmox server sets up the connection.
          </NotInDemo>
        ) : (
          connections && <AddProxmox onAdded={load} />
        )}
      </PageHead>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!connections && !problem && <p role="status" className="working">Loading…</p>}
      {connections && connections.length > 0 && (
        <ul className="cards">
          {connections.map((connection) => (
            <ConnectionCard key={connection.id} connection={connection} onRemoved={load} />
          ))}
        </ul>
      )}
    </>
  );
}

function ConnectionCard({ connection, onRemoved }: { connection: Connection; onRemoved: () => Promise<void> }) {
  const [asking, setAsking] = useState(false);
  const [addingToken, setAddingToken] = useState(false);
  const [settingUp, setSettingUp] = useState(false);
  const [problem, setProblem] = useState("");
  const can = useCan();
  // A demo has no Proxmox behind it, so its guests have nothing to link to.
  const demo = useContext(DemoContext);
  const name = connection.address.replace("https://", "");
  // The address can name this server, such as /proxmox/1. A guest that it names is brought into view instead.
  const { arrived, card } = useArrival<HTMLLIElement>(
    numberAt(window.location.pathname, 1) === connection.id && numberAt(window.location.pathname, 2) === undefined,
  );

  async function turnOff() {
    try {
      await removeActionToken(connection.id);
      await onRemoved();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  async function remove() {
    try {
      await removeProxmox(connection.id);
      await onRemoved();
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  return (
    <li ref={card} className={arrived ? "target" : undefined}>
      <div className="row">
        <h2 className="plain">{name}</h2>
        {!asking && can.admin && (
          <button type="button" className="quiet" aria-label={`Remove ${name}`} onClick={() => setAsking(true)}>
            Remove
          </button>
        )}
      </div>
      {connection.version ? (
        <p className="good">Connected, Proxmox VE {connection.version}</p>
      ) : (
        <p className="bad">{connection.problem}</p>
      )}
      {connection.certChanged && can.admin && (
        <NewCertificate
          name={`proxmox-${connection.id}`}
          where="Proxmox shows for pve-ssl.pem under your node, System, Certificates"
          why="Proxmox renews its own certificate from time to time, and it changes when you replace it."
          read={(signal) => getProxmoxCertificate(connection.id, signal)}
          confirm={(fingerprint, password) => confirmProxmoxCertificate(connection.id, fingerprint, password)}
          onDone={onRemoved}
        />
      )}
      <details className="more" open={connection.version && !connection.actionTokenId ? true : undefined}>
        <summary>Connection and permissions</summary>
        <p className="muted">Token {connection.tokenId}</p>
        {connection.version && (
          <div className="row">
            <p className="muted grow">
              {connection.actionTokenId
                ? `Actions are on, with token ${connection.actionTokenId}.`
                : "Actions are off: IBRAMENU has read-only access to this server."}
            </p>
            {!can.admin ? null : connection.actionTokenId ? (
              <button type="button" aria-label={`Turn off actions for ${name}`} onClick={() => void turnOff()}>
                Turn off actions
              </button>
            ) : (
              !addingToken && (
                <button type="button" aria-label={`Turn on actions for ${name}`} onClick={() => setAddingToken(true)}>
                  Turn on actions
                </button>
              )
            )}
          </div>
        )}
        {addingToken && !connection.actionTokenId && (
          <ActionToken
            id={connection.id}
            onCancel={() => setAddingToken(false)}
            onSaved={async () => {
              setAddingToken(false);
              await onRemoved();
            }}
          />
        )}
        {connection.version && (
          <div className="row">
            <p className="muted grow">
              {connection.createTokenId
                ? `Creating guests is on, with token ${connection.createTokenId}.`
                : "Creating guests is off."}
            </p>
            {can.admin && (
              <button
                type="button"
                aria-expanded={settingUp}
                aria-label={`Change permissions for ${name}`}
                onClick={() => setSettingUp(!settingUp)}
              >
                Change permissions
              </button>
            )}
          </div>
        )}
      </details>
      {settingUp && <Permissions connection={connection} onClose={() => setSettingUp(false)} onSaved={onRemoved} />}
      {connection.version && <InventoryView id={connection.id} address={demo ? undefined : connection.address} canAct={!!connection.actionTokenId} canCreate={!!connection.createTokenId} />}
      {asking && (
        <Question
          title="Remove this server?"
          warning="IBRAMENU forgets the token. Nothing changes on the Proxmox server."
          yes="Yes, remove"
          yesName={`Yes, remove ${name}`}
          danger
          cancel="Keep"
          onYes={() => void remove()}
          onCancel={() => setAsking(false)}
        />
      )}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
    </li>
  );
}

interface PermissionsProps {
  connection: Connection;
  onSaved: () => Promise<void>;
  onClose: () => void;
}

/** Changes what IBRAMENU may do on a connected server, with the setup command and its code. */
function Permissions({ connection, onSaved, onClose }: PermissionsProps) {
  const [levels, setLevels] = useState<LevelResult[]>();
  const field = `setupCode-${connection.id}`;

  async function save(code: string) {
    const answer = await saveSetupCode(connection.id, code);
    await onSaved();
    if (answer.levels.some((level) => level.problem)) {
      setLevels(answer.levels);
    } else {
      onClose();
    }
  }

  return (
    <div className="confirm">
      <p>
        Run one command on the Proxmox server to let IBRAMENU do more there, to limit it to certain guests, or to
        replace its tokens. The accounts it already has stay in place.
      </p>
      <SetupCommand
        id={String(connection.id)}
        withLook={false}
        control={!connection.actionTokenId}
        create={!connection.createTokenId}
      />
      <Form
        button="Save"
        onSend={(values) => save(String(values.get(field)))}
        extra={
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        }
      >
        {levels && <LevelProblems levels={levels} />}
        <Field
          name={field}
          label="Setup code"
          hint="The line that the command printed. IBRAMENU saves the tokens in it encrypted and never shows them again."
          type="password"
          autoComplete="off"
        />
      </Form>
    </div>
  );
}

interface ActionTokenProps {
  id: number;
  onSaved: () => Promise<void>;
  onCancel: () => void;
}

/** Asks for the second token, which lets IBRAMENU start and stop guests. */
function ActionToken({ id, onSaved, onCancel }: ActionTokenProps) {
  // The token is kept while the person confirms its rights.
  const [typed, setTyped] = useState<{ tokenId: string; secret: string }>();
  const [more, setMore] = useState<string[]>();

  async function save(tokenId: string, secret: string, allowMore?: boolean) {
    const answer = await setActionToken(id, tokenId, secret, allowMore);
    if (answer.state === "saved") {
      await onSaved();
    } else {
      setTyped({ tokenId, secret });
      setMore(answer.rights);
    }
  }

  const cancel = (
    <button type="button" onClick={onCancel}>
      Cancel
    </button>
  );

  if (more && typed) {
    return (
      <Form button="Use it anyway" onSend={() => save(typed.tokenId, typed.secret, true)} extra={cancel}>
        <p>
          <strong>This token can do more than IBRAMENU needs.</strong> A more limited token is safer if it ever leaks. Beyond VM.PowerMgmt, VM.Snapshot, VM.Snapshot.Rollback, VM.Backup and Datastore.AllocateSpace, it has:
        </p>
        <p>
          <code className="wrap">{more.join(", ")}</code>
        </p>
      </Form>
    );
  }

  return (
    <Form
      button="Turn on actions"
      onSend={(values) => save(String(values.get(`actionTokenId-${id}`)), String(values.get(`actionSecret-${id}`)))}
      extra={cancel}
    >
      <p>
        A second token lets IBRAMENU start, stop, snapshot and back up guests. The first token stays read-only. Every action is logged with your name.
      </p>
      <p>
        Quickest: "Change permissions" on this server sets up the account and token with one command.
      </p>
      <Field
        name={`actionTokenId-${id}`}
        label="Action token ID"
        hint="For example ibramenu-actions@pve!actions."
        check={tokenId("ibramenu-actions@pve!actions")}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
      />
      <Field
        name={`actionSecret-${id}`}
        label="Action token secret"
        hint="IBRAMENU saves it encrypted and never shows it again."
        type="password"
        autoComplete="off"
      />
      <details>
        <summary>How do I create this token?</summary>
        <p>
          Run these on the Proxmox server as root. The last one prints the secret. If you leave a privilege out, IBRAMENU can't do that part.
        </p>
        <pre>
          {'pveum role add IbramenuPower --privs "VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace"\n' +
            "pveum user add ibramenu-actions@pve\n" +
            "pveum acl modify /vms --users ibramenu-actions@pve --roles IbramenuPower\n" +
            "pveum acl modify /storage --users ibramenu-actions@pve --roles IbramenuPower\n" +
            "pveum user token add ibramenu-actions@pve actions --privsep 0"}
        </pre>
        <p>
          To limit it to certain guests, use a path such as <code>/vms/105</code> for each, instead of <code>/vms</code>. The <code>/storage</code> line is only for backups. To allow one storage, use a path such as <code>/storage/backups</code>.
        </p>
        <p>
          Role from an earlier version? These two commands add the new privileges. The token stays the same.
        </p>
        <pre>
          {'pveum role modify IbramenuPower --privs "VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace"\n' +
            "pveum acl modify /storage --users ibramenu-actions@pve --roles IbramenuPower"}
        </pre>
      </details>
    </Form>
  );
}

type Confirm = Exclude<ProxmoxAnswer, { state: "connected" }>;

function AddProxmox({ onAdded }: { onAdded: () => Promise<void> }) {
  // The request is kept while the person confirms something about it.
  const [request, setRequest] = useState<ProxmoxRequest>();
  const [confirm, setConfirm] = useState<Confirm>();
  const [formNumber, setFormNumber] = useState(0);
  // Either the setup code from IBRAMENU's command, or a token made by hand.
  const [byHand, setByHand] = useState(false);
  const [levels, setLevels] = useState<LevelResult[]>();

  async function send(next: ProxmoxRequest) {
    const answer = await addProxmox(next);
    if (answer.state === "connected") {
      setLevels(answer.levels);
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
            <strong>Is this your server?</strong> Its certificate is self-signed, so compare this fingerprint with the one Proxmox shows for <code>pve-ssl.pem</code> under your node, System, Certificates.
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
            <strong>This token can do more than read.</strong> IBRAMENU only reads with it, so a read-only token is safer if it ever leaks. Guest actions use a second token, added later. Beyond read access, it has:
          </p>
          <p>
            <code className="wrap">{confirm.rights.join(", ")}</code>
          </p>
        </Form>
      )}

      {levels && <LevelProblems levels={levels} />}

      {/* Hidden, not removed, so that Cancel brings back what was typed. */}
      <div hidden={!!confirm}>
        {!byHand && (
          <>
            <p>
              IBRAMENU sets up its own accounts on your Proxmox server. Choose what it may do, run one command on the
              server, and paste the code it gives you.
            </p>
            <SetupCommand id="new" withLook />
          </>
        )}
        <Form
          key={formNumber}
          button="Connect"
          onSend={(values) =>
            send(
              byHand
                ? {
                    address: String(values.get("address")),
                    tokenId: String(values.get("tokenId")),
                    secret: String(values.get("secret")),
                  }
                : { address: String(values.get("address")), code: String(values.get("setupCode")) },
            )
          }
          extra={
            <button type="button" className="quiet" onClick={() => setByHand(!byHand)}>
              {byHand ? "Use a setup code instead" : "Enter a token manually instead"}
            </button>
          }
        >
          <Field
            name="address"
            label="Address"
            hint="For example pve.example.net or 192.0.2.10. Port 8006 is used unless you specify another."
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
          />
          {!byHand && (
            <Field
              name="setupCode"
              label="Setup code"
              hint="The line that the command printed. IBRAMENU saves the tokens in it encrypted and never shows them again."
              type="password"
              autoComplete="off"
            />
          )}
          {byHand && (
            <>
              <Field
                name="tokenId"
                label="Token ID"
                hint="For example ibramenu@pve!ibramenu."
                check={tokenId("ibramenu@pve!ibramenu")}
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
                <p>Run these commands on the Proxmox server, as root. The last one prints the secret.</p>
                <pre>
                  {"pveum user add ibramenu@pve\n" +
                    "pveum acl modify / --users ibramenu@pve --roles PVEAuditor\n" +
                    "pveum user token add ibramenu@pve ibramenu --privsep 0"}
                </pre>
              </details>
            </>
          )}
        </Form>
      </div>
    </section>
  );
}
