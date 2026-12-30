import { useState } from "react";

/** A newer version of IBRAMENU that has been released. */
export interface NewerVersion {
  version: string;
  /** The page with the release notes. */
  url: string;
}

/** Where the guide explains how to update, for each way of installing. */
export const updateGuide = "https://github.com/ibracorp/ibramenu/blob/v3/platform/docs/update.md";

const key = "ibramenu-update-hidden";

function hidden() {
  try {
    return window.localStorage.getItem(key) ?? "";
  } catch {
    return "";
  }
}

/**
 * The strip under the bar that tells an administrator about a newer version.
 * Nothing is installed from here: it links to the release notes and the guide.
 * Hiding it lasts until the next version comes out.
 */
export function UpdateNotice({ update }: { update: NewerVersion }) {
  const [dismissed, setDismissed] = useState(hidden);
  if (dismissed === update.version) return null;

  function hide() {
    try {
      window.localStorage.setItem(key, update.version);
    } catch {
      // A browser that keeps nothing: it stays hidden until the page is loaded again.
    }
    setDismissed(update.version);
  }

  return (
    <p className="demo update" role="note">
      <strong>Update</strong>
      <span>
        IBRAMENU {update.version} is available.{" "}
        <a href={update.url} target="_blank" rel="noreferrer">
          What's new
        </a>{" "}
        ·{" "}
        <a href={updateGuide} target="_blank" rel="noreferrer">
          How to update
        </a>
      </span>
      <button type="button" className="quiet" onClick={hide}>
        Hide
      </button>
    </p>
  );
}
