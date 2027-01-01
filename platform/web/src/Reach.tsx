import type { CatalogueApp } from "./api";

/**
 * Who can reach a server, as far as its address says:
 *
 *   public    an address of the internet
 *   shared    100.64.0.0/10, which internet providers share between customers and Tailscale uses
 *   private   an address of a home or office network
 *   unknown   a name, an address of the server itself, or one that says nothing
 *
 * An address never says everything. A router can forward a port to a private address, a
 * firewall in front of a public one can block it, and a server can have more addresses than
 * the one IBRAMENU knows. So nothing here ever says that an app can't be reached.
 */
export type Reach = "public" | "shared" | "private" | "unknown";

/** Whether an IPv4 address given as a number is in a block, written "10.0.0.0/8". */
function within4(address: number, block: string): boolean {
  const [start = "", bits] = block.split("/");
  const first = start.split(".").reduce((sum, part) => sum * 256 + Number(part), 0);
  const size = 2 ** (32 - Number(bits));
  return address >= first && address < first + size;
}

/** IPv4 blocks that aren't addresses of the internet, each with what it is instead. */
const blocks4: [string, Reach][] = [
  ["10.0.0.0/8", "private"],
  ["172.16.0.0/12", "private"],
  ["192.168.0.0/16", "private"],
  ["100.64.0.0/10", "shared"],
  ["0.0.0.0/8", "unknown"],
  ["127.0.0.0/8", "unknown"], // the server itself: what the agent says when it finds no route
  ["169.254.0.0/16", "unknown"], // link-local
  ["192.0.0.0/24", "unknown"], // protocol assignments
  ["192.0.2.0/24", "unknown"], // the three blocks for examples in guides
  ["198.51.100.0/24", "unknown"],
  ["203.0.113.0/24", "unknown"],
  ["198.18.0.0/15", "unknown"], // benchmarks
  ["224.0.0.0/3", "unknown"], // multicast and reserved
];

/** Says who can reach a server, going by one of its addresses. */
export function reachOf(address: string | undefined): Reach {
  const text = (address ?? "").trim().toLowerCase().replace(/^\[|\]$/g, "").replace(/\/\d+$/, "");
  const parts = text.split(".");
  if (parts.length === 4 && parts.every((part) => /^(0|[1-9][0-9]{0,2})$/.test(part) && Number(part) <= 255)) {
    const number = parts.reduce((sum, part) => sum * 256 + Number(part), 0);
    return blocks4.find(([block]) => within4(number, block))?.[1] ?? "public";
  }
  // IPv6 is told apart by how it starts. Anything else that has a colon says nothing.
  if (/^[0-9a-f:]+(%.+)?$/.test(text) && text.includes(":")) {
    if (/^f[cd][0-9a-f]{2}:/.test(text)) return "private"; // unique local addresses
    if (/^2001:0?db8:/.test(text)) return "unknown"; // examples in guides
    if (/^[23][0-9a-f]{3}:/.test(text)) return "public"; // 2000::/3, every address in use on the internet
  }
  return "unknown";
}

const startWords: [NonNullable<CatalogueApp["start"]>, string][] = [
  ["open", "No sign-in"],
  ["setup", "First visitor becomes the administrator"],
  ["password", "Starts with a password anyone can look up"],
  ["signup", "Anyone can create an account"],
];

interface Props {
  /** The server's address, or nothing when IBRAMENU doesn't know it. */
  address?: string;
  /** Said in place of the usual words when there is no address, such as for a server that doesn't exist yet. */
  noAddress?: string;
  hostName: string;
  /** The apps that are about to be installed. */
  apps: CatalogueApp[];
}

/**
 * Before apps are installed: who will be able to reach them, going by the server's address,
 * and which of them let a stranger in. It shows nothing when there is nothing to say, which
 * is not the same as "nobody can reach this".
 */
export function ReachNote({ address, noAddress, hostName, apps }: Props) {
  const published = apps.filter((app) => app.published);
  const risky = published.filter((app) => app.start);
  const reach = reachOf(address);
  if (published.length === 0 || (reach !== "public" && risky.length === 0)) return null;

  const one = published.length === 1;
  const them = published.length === 1 && published[0] ? published[0].name : "these apps";
  const port = one ? "its port" : "their ports";
  let lead: string;
  let title = "";
  if (reach === "public") {
    title = "Public address.";
    lead = `${address} is an address on the internet, so anyone can reach ${them} as soon as ${one ? "it starts" : "they start"}, unless a firewall in front of ${hostName} blocks ${port}. A firewall on ${hostName} itself, such as ufw, doesn't stop ports that Docker opens.`;
  } else if (reach === "shared") {
    title = "Shared address.";
    lead = `${address} is in the range that Tailscale and some internet providers use, so everyone on that network can reach ${them}. Whether the internet can too depends on what is in front of ${hostName}, which IBRAMENU can't see.`;
  } else if (reach === "private") {
    lead = `${address} is a private address, so ${them} ${one ? "is" : "are"} open to everyone on your network. The internet can reach ${one ? "it" : "them"} too if your router forwards ${port}, or if ${hostName} has a public IPv6 address, which IBRAMENU can't see yet.`;
  } else {
    lead = address
      ? `IBRAMENU can't tell from ${address} whether ${hostName} can be reached from the internet. If it can, so can ${them}.`
      : (noAddress ?? `IBRAMENU couldn't read the address of ${hostName}, so it can't tell whether the internet can reach it. If it can, so can ${them}.`);
  }

  return (
    <div role="note" aria-label="Who can reach this" className={reach === "public" || reach === "shared" ? "reach bad" : "reach"}>
      <p>
        {title && <strong>{title} </strong>}
        {lead}
      </p>
      {risky.length > 0 && (
        <ul className="plain">
          {startWords.map(([start, words]) => {
            const names = risky.filter((app) => app.start === start).map((app) => app.name);
            return names.length > 0 ? (
              <li key={start}>
                <strong>{words}:</strong> {names.join(", ")}
              </li>
            ) : null;
          })}
        </ul>
      )}
    </div>
  );
}
