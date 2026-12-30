/** Where the guide explains HTTPS. */
const guide = "https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/https.md#https";

/** Whether what this page sends can be read on the way. A browser's own machine counts as safe. */
export function isUnencrypted(location: Pick<Location, "protocol" | "hostname">) {
  const local = ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname) || location.hostname.endsWith(".localhost");
  return location.protocol === "http:" && !local;
}

/**
 * Warns on every page while the connection is plain HTTP: with IBRAMENU's HTTPS
 * turned off, or behind a reverse proxy that has no HTTPS of its own.
 */
export function Unencrypted() {
  if (!isUnencrypted(window.location)) return null;
  return (
    <p className="unencrypted" role="note">
      <strong>This connection isn't encrypted.</strong> Anyone on the network between you and IBRAMENU could read your
      password or change what this page shows.{" "}
      <a href={guide} target="_blank" rel="noreferrer">
        How to use HTTPS
      </a>
    </p>
  );
}
